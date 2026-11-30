package de.dmp.server.service.archive;

import de.dmp.server.service.archive.request.ChunkRequest;
import de.dmp.server.service.archive.request.UploadRequest;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;
import de.dmp.server.service.archive.response.UploadResult;
import de.dmp.server.service.archive.response.UploadStatus;
import de.dmp.server.service.transfer.ResumableTransferService;
import de.dmp.server.service.transfer.TransferRequest;
import de.dmp.server.service.transfer.TransferStatus;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;
import org.springframework.util.unit.DataSize;
import org.springframework.web.server.ResponseStatusException;
import org.springframework.http.HttpStatus;
import org.reactivestreams.Publisher;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicLong;

@Service
public class DefaultArchiveFacade implements ArchiveFacade {

	private final long bufferSize;
	private final Archive archive;
	private final ResumableTransferService transfers;

	@Autowired
	public DefaultArchiveFacade(
			Archive archive,
			ResumableTransferService transfers,
			@Value("${archive.buffer-size:10MB}") DataSize bufferSize) {
		this(archive, transfers, bufferSize.toBytes());
	}

	public DefaultArchiveFacade(Archive archive, ResumableTransferService transfers, long bufferSize) {
		if (bufferSize < 0) throw new IllegalArgumentException("Archive buffer size cannot be negative");
		this.archive = archive;
		this.transfers = transfers;
		this.bufferSize = bufferSize;
	}

	@Override
	public Mono<UploadResult> upload(UploadRequest request) {
		if (request == null) return Mono.error(new IllegalArgumentException("Upload request is required"));
		if (request.size() < 0) return Mono.error(new ResponseStatusException(HttpStatus.BAD_REQUEST, "Upload size cannot be negative"));
		if (request.size() <= bufferSize) {
			if (request.content() == null) {
				return Mono.error(new ResponseStatusException(HttpStatus.BAD_REQUEST, "Buffered uploads require file content"));
			}
			return archive.store(request.content(), request.filename())
					.flatMap(stored -> validateStoredFile(stored, request))
					.map(UploadResult.Completed::new);
		}

		TransferRequest transferRequest = new TransferRequest(
				request.filename(), request.size(), request.checksum(), request.description(), request.fileType(), request.tags());
		return Mono.fromCallable(() -> transfers.create(transferRequest))
				.subscribeOn(Schedulers.boundedElastic())
				.flatMap(status -> {
					if (request.content() == null) return Mono.just(toUploadStatus(status));
					return appendContent(status.transferId(), request.content(), request.size())
							.onErrorResume(error -> cancel(status.transferId())
									.onErrorResume(cleanup -> {
										error.addSuppressed(cleanup);
										return Mono.empty();
									})
									.then(Mono.error(error)));
				})
				.map(status -> new UploadResult.InProgress(status.id(), status.offset(), status.length()));
	}

	@Override
	public Mono<UploadStatus> getStatus(UUID id) {
		return Mono.fromCallable(() -> toUploadStatus(transfers.status(id)))
				.subscribeOn(Schedulers.boundedElastic());
	}

	@Override
	public Mono<UploadStatus> appendChunk(UUID id, ChunkRequest request) {
		return Mono.fromCallable(() -> toUploadStatus(transfers.append(
				id, request.start(), request.end(), request.total(), request.content())))
				.subscribeOn(Schedulers.boundedElastic());
	}

	@Override
	public Mono<StoredFile> complete(UUID id) {
		return Mono.fromCallable(() -> transfers.complete(id))
				.subscribeOn(Schedulers.boundedElastic())
				.flatMap(upload -> {
					if (upload.completedStorageKey() != null) {
						return Mono.fromCallable(() -> new StoredFile(
								new StorageReference(upload.completedStorageKey()),
								Files.size(upload.path()),
								upload.sha256()))
								.subscribeOn(Schedulers.boundedElastic());
					}
					return Mono.fromCallable(() -> transfers.beginFinalization(id))
							.subscribeOn(Schedulers.boundedElastic())
							.flatMap(started -> {
								if (!started) {
									return Mono.error(new ResponseStatusException(
											HttpStatus.CONFLICT, "Transfer is already being completed"));
								}
								StorageReference reference = new StorageReference(id.toString());
								return archive.store(upload.path(), upload.filename(), reference)
										.flatMap(stored -> Mono.fromRunnable(() -> transfers.markCompleted(id, reference.id()))
												.subscribeOn(Schedulers.boundedElastic())
												.thenReturn(stored))
										.doFinally(ignored -> transfers.endFinalization(id));
							});
				});
	}

	@Override
	public Mono<ArchivedFile> download(StorageReference reference) {
		return archive.retrieve(reference);
	}

	@Override
	public Mono<Void> delete(StorageReference reference) {
		return archive.delete(reference);
	}

	@Override
	public Mono<Void> cancel(UUID id) {
		return Mono.<Void>fromRunnable(() -> {
			if (transfers.status(id).completed()) {
				throw new ResponseStatusException(HttpStatus.CONFLICT, "Completed transfers cannot be cancelled");
			}
			transfers.delete(id);
		})
				.subscribeOn(Schedulers.boundedElastic());
	}

	private Mono<StoredFile> validateStoredFile(StoredFile stored, UploadRequest request) {
		boolean wrongSize = stored.size() != request.size();
		boolean wrongChecksum = request.checksum() != null
				&& !request.checksum().equalsIgnoreCase(stored.checksum());
		if (!wrongSize && !wrongChecksum) return Mono.just(stored);

		ResponseStatusException failure = new ResponseStatusException(
				wrongSize ? HttpStatus.BAD_REQUEST : HttpStatus.UNPROCESSABLE_ENTITY,
				wrongSize ? "Upload size does not match the declared size" : "Upload checksum does not match");
		return archive.delete(stored.reference())
				.onErrorResume(cleanup -> {
					failure.addSuppressed(cleanup);
					return Mono.empty();
				})
				.then(Mono.error(failure));
	}

	private Mono<UploadStatus> appendContent(UUID id, Publisher<ByteBuffer> content, long total) {
		AtomicLong offset = new AtomicLong();
		return Flux.from(content)
				.concatMap(buffer -> Mono.fromCallable(() -> {
					ByteBuffer remaining = buffer.slice();
					while (remaining.hasRemaining()) {
						int length = Math.min(remaining.remaining(), ResumableTransferService.MAX_CHUNK_SIZE);
						byte[] bytes = new byte[length];
						remaining.get(bytes);
						long start = offset.get();
						TransferStatus status = transfers.append(id, start, start + length - 1, total, bytes);
						offset.set(status.offset());
					}
					return offset.get();
				}).subscribeOn(Schedulers.boundedElastic()))
				.then(Mono.fromCallable(() -> toUploadStatus(transfers.status(id)))
						.subscribeOn(Schedulers.boundedElastic()));
	}

	private UploadStatus toUploadStatus(TransferStatus status) {
		return new UploadStatus(status.transferId(), status.offset(), status.length(), status.completed());
	}
}
