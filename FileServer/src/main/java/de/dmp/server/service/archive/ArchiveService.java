package de.dmp.server.service.archive;

import de.dmp.server.service.archive.ops.ArchiveOperation;
import de.dmp.server.service.archive.ops.DeleteOperation;
import de.dmp.server.service.archive.ops.RetrieveOperation;
import de.dmp.server.service.archive.ops.StoreOperation;
import de.dmp.server.service.archive.ops.StorePathOperation;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;

import org.reactivestreams.Publisher;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;
import reactor.core.scheduler.Schedulers;

import java.io.IOException;
import java.nio.file.Path;
import java.util.List;

public class ArchiveService implements Archive {

	private static final int DEFAULT_WORKERS = 2;
	private final ArchiveContext context;
	private final Scheduler scheduler;

	public ArchiveService(Path uploadDir) throws IOException {

		this(uploadDir, DEFAULT_WORKERS);
	}

	public ArchiveService(Path uploadDir, int workers) throws IOException {
		this(uploadDir, workers, List.of(new ZipArchiveStorageStrategy()));
	}

	public ArchiveService(Path uploadDir, int workers, List<ArchiveStorageStrategy> strategies) throws IOException {
		if (workers < 1) throw new IllegalArgumentException("Archive worker count must be positive");
		this.context = ArchiveContext.create(uploadDir, strategies);
		this.scheduler = Schedulers.newBoundedElastic(workers, 100000, "archive");
	}

	@Override
	public Path getUploadDir() {

		return context.uploadDir();
	}

	@Override
	public Mono<StoredFile> store(Publisher<java.nio.ByteBuffer> content, String filename) {
		return execute(new StoreOperation(content, filename));
	}

	@Override
	public Mono<StoredFile> store(Path source, String filename, StorageReference reference) {
		return execute(new StorePathOperation(source, filename, reference));
	}

	@Override
	public Mono<Void> delete(StorageReference reference) {
		return execute(new DeleteOperation(reference));
	}

	@Override
	public Mono<ArchivedFile> retrieve(StorageReference reference) {
		return execute(new RetrieveOperation(reference));
	}

	private <T> Mono<T> execute(ArchiveOperation<T> operation) {
		return operation.execute(context, scheduler);
	}

	@Override
	public void close() {

		scheduler.dispose();
	}

}
