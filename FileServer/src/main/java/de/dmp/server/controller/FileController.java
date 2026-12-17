package de.dmp.server.controller;


import de.dmp.server.data.FileType;
import de.dmp.server.data.dto.MetadataDto;
import de.dmp.server.data.Metadata;
import de.dmp.server.service.ReactiveMetadataService;
import de.dmp.server.service.events.FileEvents;
import de.dmp.server.service.archive.Archive;
import de.dmp.server.service.archive.request.ChunkRequest;
import de.dmp.server.service.archive.request.UploadRequest;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StorageReference;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.UploadResult;
import de.dmp.server.service.archive.response.UploadStatus;
import lombok.extern.slf4j.Slf4j;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferUtils;
import org.springframework.core.io.buffer.DefaultDataBufferFactory;
import org.springframework.http.*;
import org.springframework.http.codec.multipart.FilePart;
import org.springframework.web.bind.annotation.*;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

import java.nio.charset.StandardCharsets;
import java.io.FilterInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.time.Instant;
import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.nio.ByteBuffer;
import java.util.UUID;
import java.util.regex.Matcher;
import java.util.regex.Pattern;


@Slf4j
@RestController
@RequestMapping("/files")
@RestControllerAdvice
public class FileController {

	private final Archive archive;
	private final ReactiveMetadataService metadataService;
	private final FileEvents fileEvents;

	@Autowired
	public FileController(Archive archive, ReactiveMetadataService metadataService, FileEvents fileEvents) {
		this.metadataService = metadataService;
		this.archive = archive;
		this.fileEvents = fileEvents;
	}

	@GetMapping("/all")
	public Mono<List<MetadataDto>> listFiles() {

		return metadataService.findAll().collectList();
	}

	@GetMapping("/tagged/{tag}")
	public Mono<List<MetadataDto>> listFilesByTag(@PathVariable("tag") String tagName) {

		return metadataService.findByTagName(tagName).collectList();
	}

	@GetMapping("/{id}")
	public Mono<Optional<MetadataDto>> getFileById(@PathVariable("id") UUID id) {

		return metadataService.findDtoById(id).map(Optional::of).defaultIfEmpty(Optional.empty());
	}

	@GetMapping("/{id}/download")
	public Mono<ResponseEntity<Flux<DataBuffer>>> download(
			@PathVariable("id") UUID id,
			@RequestHeader(value = HttpHeaders.RANGE, required = false) String range,
			@RequestHeader(value = HttpHeaders.IF_RANGE, required = false) String ifRange) {

		return metadataService.findDtoById(id)
				.flatMap(metadata -> archive.download(new StorageReference(metadata.fileLocation()))
						.map(archivedFile -> openDownload(metadata, archivedFile, range, ifRange)))
				.defaultIfEmpty(ResponseEntity.notFound().build());
	}

	@DeleteMapping("/{id}")
	public Mono<ResponseEntity<Void>> delete(@PathVariable UUID id) {
		return metadataService.findDtoById(id)
				.flatMap(metadata -> archive.delete(new StorageReference(metadata.fileLocation()))
						.then(metadataService.deleteById(id))
						.doOnSuccess(ignored -> fileEvents.deleted(id))
						.thenReturn(ResponseEntity.noContent().<Void>build()))
				.defaultIfEmpty(ResponseEntity.notFound().<Void>build());
	}

	private ResponseEntity<Flux<DataBuffer>> openDownload(
			MetadataDto metadata, ArchivedFile archivedFile, String rangeHeader, String ifRange) {
		long size = archivedFile.size();
		String etag = archivedFile.sha256() == null ? null : "\"" + archivedFile.sha256() + "\"";
		boolean useRange = rangeHeader != null && size >= 0 && (ifRange == null || ifRange.equals(etag));
		Range range = null;
		if (useRange) {
			try {
				range = parseRange(rangeHeader, size);
			} catch (IllegalArgumentException ex) {
				return ResponseEntity.status(HttpStatus.REQUESTED_RANGE_NOT_SATISFIABLE)
						.header(HttpHeaders.CONTENT_RANGE, "bytes */" + size)
						.header(HttpHeaders.ACCEPT_RANGES, "bytes")
						.build();
			}
		}
		var response = ResponseEntity.status(range == null ? HttpStatus.OK : HttpStatus.PARTIAL_CONTENT)
		                                   .contentType(MediaType.APPLICATION_OCTET_STREAM)
		                                   .header(HttpHeaders.ACCEPT_RANGES, "bytes")
		                                   .header(
				                                   HttpHeaders.CONTENT_DISPOSITION,
				                                   ContentDisposition.attachment()
				                                                     .filename(
						                                                     metadata.name(),
						                                                     StandardCharsets.UTF_8
				                                                              )
				                                                     .build()
				                                                     .toString()
		                                          );

		if (etag != null) response.eTag(etag);
		if (size >= 0) response.contentLength(range == null ? size : range.length());
		if (range != null) response.header(HttpHeaders.CONTENT_RANGE,
				"bytes " + range.start() + "-" + range.end() + "/" + size);

		Range selectedRange = range;
		Flux<DataBuffer> content = DataBufferUtils.readInputStream(() -> {
			InputStream input = archivedFile.content().getInputStream();
			if (selectedRange == null) return input;
			input.skipNBytes(selectedRange.start());
			return new LimitedInputStream(input, selectedRange.length());
		}, DefaultDataBufferFactory.sharedInstance, 8192).subscribeOn(Schedulers.boundedElastic());
		return response.body(content);
	}

	private Range parseRange(String header, long size) {
		Matcher matcher = Pattern.compile("^bytes=(\\d*)-(\\d*)$").matcher(header);
		if (!matcher.matches() || size == 0) throw new IllegalArgumentException("Invalid range");
		long start;
		long end;
		try {
			if (matcher.group(1).isEmpty()) {
				long suffix = Long.parseLong(matcher.group(2));
				if (suffix <= 0) throw new IllegalArgumentException("Invalid suffix range");
				start = Math.max(0, size - suffix);
				end = size - 1;
			} else {
				start = Long.parseLong(matcher.group(1));
				end = matcher.group(2).isEmpty() ? size - 1 : Long.parseLong(matcher.group(2));
				if (start >= size || end < start) throw new IllegalArgumentException("Unsatisfiable range");
				end = Math.min(end, size - 1);
			}
		} catch (NumberFormatException ex) {
			throw new IllegalArgumentException("Invalid range", ex);
		}
		return new Range(start, end);
	}

	@PostMapping(consumes = MediaType.APPLICATION_JSON_VALUE)
	public Mono<ResponseEntity<UploadResult>> upload(
			@RequestBody ResumableUploadRequest request) {
		if (request.description() == null || request.description().isBlank()) {
			return Mono.error(new org.springframework.web.server.ResponseStatusException(
					HttpStatus.BAD_REQUEST, "Upload description is required"));
		}
		UploadRequest upload = new UploadRequest(
				request.filename(), request.size(), request.sha256(), request.description(),
				request.fileType(), request.tags(), null);
		return archive.upload(upload)
				.flatMap(result -> {
					if (!(result instanceof UploadResult.InProgress inProgress)) {
						return Mono.error(new org.springframework.web.server.ResponseStatusException(
								HttpStatus.BAD_REQUEST, "Buffered uploads require file content"));
					}
					return inProgressResponse(inProgress, request.filename(), request.description(),
							request.fileType(), request.tags(), HttpStatus.CREATED);
				});
	}

	@RequestMapping(value = "/transfers/{id}", method = {RequestMethod.GET, RequestMethod.HEAD})
	public Mono<ResponseEntity<UploadStatus>> transferStatus(@PathVariable UUID id) {
		return archive.getStatus(id)
				.map(status -> ResponseEntity.ok()
						.header("Upload-Offset", Long.toString(status.offset()))
						.header("Upload-Length", Long.toString(status.length()))
						.body(status));
	}

	@PatchMapping(value = "/transfers/{id}", consumes = MediaType.APPLICATION_OCTET_STREAM_VALUE)
	public Mono<ResponseEntity<Void>> appendTransferChunk(@PathVariable UUID id,
			@RequestHeader(HttpHeaders.CONTENT_RANGE) String contentRange, @RequestBody byte[] chunk) {
		Matcher matcher = Pattern.compile("^bytes (\\d+)-(\\d+)/(\\d+)$").matcher(contentRange);
		if (!matcher.matches()) {
			return Mono.error(new org.springframework.web.server.ResponseStatusException(
					HttpStatus.BAD_REQUEST, "Content-Range must use bytes start-end/total"));
		}
		return archive.appendChunk(id, new ChunkRequest(
						Long.parseLong(matcher.group(1)), Long.parseLong(matcher.group(2)),
						Long.parseLong(matcher.group(3)), chunk))
				.onErrorMap(NumberFormatException.class, error -> new org.springframework.web.server.ResponseStatusException(
						HttpStatus.BAD_REQUEST, "Content-Range values exceed the supported size", error))
				.map(status -> ResponseEntity.noContent()
						.header("Upload-Offset", Long.toString(status.offset())).build());
	}

	@PostMapping("/transfers/{id}/complete")
	public Mono<ResponseEntity<StoredFile>> completeUpload(@PathVariable UUID id) {
		return archive.complete(id).map(ResponseEntity::ok);
	}

	@DeleteMapping("/transfers/{id}")
	public Mono<ResponseEntity<Void>> deleteTransfer(@PathVariable UUID id) {
		return archive.cancel(id)
				.then(metadataService.deleteById(id))
				.thenReturn(ResponseEntity.noContent().build());
	}

	@GetMapping("/named/{name}")
	public Mono<List<MetadataDto>> getFilesByName(@PathVariable("name") String name) {

		return metadataService.findByName(name).collectList();
	}

	@PostMapping(consumes = MediaType.MULTIPART_FORM_DATA_VALUE)
	public Mono<ResponseEntity<UploadResult>> upload(
			@RequestPart("file") FilePart file,
			@RequestPart("metadata") UploadMetadataRequest metadata
	                                          ) {

		return Mono.defer(() -> {
			if (metadata.description() == null || metadata.description().isBlank()) {
				return Mono.error(new org.springframework.web.server.ResponseStatusException(
						HttpStatus.BAD_REQUEST, "Upload description is required"));
			}
			try {
				FileType.parse(metadata.fileType());
			} catch (IllegalArgumentException ex) {
				return Mono.error(new org.springframework.web.server.ResponseStatusException(HttpStatus.BAD_REQUEST, ex.getMessage(), ex));
			}
			long size = metadata.size() == null ? file.headers().getContentLength() : metadata.size();
			if (size < 0) {
				return Mono.error(new org.springframework.web.server.ResponseStatusException(
						HttpStatus.BAD_REQUEST, "Upload size must be provided"));
			}
			UploadRequest request = new UploadRequest(
					file.filename(), size, metadata.checksum(), metadata.description(),
					metadata.fileType(), metadata.tags(), fileContent(file));
			return archive.upload(request)
					.flatMap(result -> {
						if (result instanceof UploadResult.Completed completed) {
							StoredFile stored = completed.storedFile();
							return persistUpload(file, metadata, stored)
									.doOnNext(saved -> fileEvents.uploaded(saved.getId()))
									.thenReturn(ResponseEntity.status(HttpStatus.CREATED).body(result))
									.onErrorResume(error -> deleteArchive(stored.reference())
											.onErrorResume(cleanup -> {
												error.addSuppressed(cleanup);
												return Mono.empty();
											})
											.then(Mono.error(error)));
						}
						UploadResult.InProgress inProgress = (UploadResult.InProgress) result;
						return inProgressResponse(inProgress, file.filename(), metadata.description(),
								metadata.fileType(), metadata.tags(), HttpStatus.ACCEPTED);
					});
		})
				.cache();
	}

	private Mono<ResponseEntity<UploadResult>> inProgressResponse(
			UploadResult.InProgress inProgress,
			String filename,
			String description,
			String fileType,
			Set<String> tags,
			HttpStatus status) {
		MetadataDto transferMetadata = new MetadataDto(
				inProgress.transferId(), filename, description, inProgress.transferId().toString(),
				Instant.now(), fileType, tags);
		ResponseEntity<UploadResult> response = ResponseEntity.status(status)
				.location(java.net.URI.create("/files/transfers/" + inProgress.transferId()))
				.header("Upload-Offset", Long.toString(inProgress.offset()))
				.header("Upload-Length", Long.toString(inProgress.length()))
				.body(inProgress);
		return metadataService.create(transferMetadata)
				.thenReturn(response)
				.onErrorResume(error -> archive.cancel(inProgress.transferId())
						.onErrorResume(cleanup -> {
							error.addSuppressed(cleanup);
							return Mono.empty();
						})
						.then(Mono.error(error)));
	}

	private Mono<Metadata> persistUpload(FilePart file, UploadMetadataRequest metadata, StoredFile stored) {
		MetadataDto replacement = new MetadataDto(
				file.filename(), metadata.description(), stored.reference().id(), metadata.fileType(), metadata.tags());
		Mono<Metadata> existing = metadata.uuid() == null
				? Mono.empty() : metadataService.findById(metadata.uuid());
		return existing.flatMap(old -> {
			String oldStorageKey = old.getFileLocation();
			return metadataService.update(old, replacement)
					.flatMap(updated -> deleteArchive(new StorageReference(oldStorageKey))
							.onErrorResume(ex -> {
								log.warn("Failed to delete archive for {}", oldStorageKey, ex);
								return Mono.empty();
							})
							.thenReturn(updated));
		}).switchIfEmpty(Mono.defer(() -> metadataService.create(replacement)));
	}

	private Mono<Void> deleteArchive(StorageReference reference) {
		return archive.delete(reference);
	}

	private org.reactivestreams.Publisher<ByteBuffer> fileContent(FilePart file) {
		return file.content().map(buffer -> {
			try {
				byte[] content = new byte[buffer.readableByteCount()];
				buffer.read(content);
				return ByteBuffer.wrap(content);
			} finally {
				DataBufferUtils.release(buffer);
			}
		});
	}


	private record Range(long start, long end) {
		long length() {
			return end - start + 1;
		}
	}


	private static final class LimitedInputStream extends FilterInputStream {
		private long remaining;

		private LimitedInputStream(InputStream input, long limit) {
			super(input);
			remaining = limit;
		}

		@Override
		public int read() throws IOException {
			if (remaining == 0) return -1;
			int value = super.read();
			if (value != -1) remaining--;
			return value;
		}

		@Override
		public int read(byte[] buffer, int offset, int length) throws IOException {
			if (length == 0) return 0;
			if (remaining == 0) return -1;
			int count = super.read(buffer, offset, (int) Math.min(length, remaining));
			if (count > 0) remaining -= count;
			return count;
		}
	}

}
