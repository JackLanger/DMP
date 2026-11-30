package de.dmp.server.service.archive.ops;

import com.github.f4b6a3.ulid.UlidCreator;
import de.dmp.server.service.archive.ArchiveContext;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;
import lombok.extern.slf4j.Slf4j;
import org.reactivestreams.Publisher;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;

import java.io.OutputStream;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;

@Slf4j
public record StoreOperation(Publisher<ByteBuffer> content, String filename) implements ArchiveOperation<StoredFile> {

	@Override
	public Mono<StoredFile> execute(ArchiveContext context, Scheduler scheduler) {
		return Mono.usingWhen(
				Mono.fromCallable(() -> Files.createTempFile(context.uploadDir(), "tmp", ".upload"))
						.subscribeOn(scheduler),
				destination -> Mono.fromCallable(() -> Files.newOutputStream(destination, StandardOpenOption.TRUNCATE_EXISTING))
						.subscribeOn(scheduler)
						.flatMap(output -> Flux.from(content)
								.concatMap(buffer -> Mono.fromRunnable(() -> write(output, buffer)).subscribeOn(scheduler))
								.then(Mono.fromRunnable(() -> close(output)).subscribeOn(scheduler))
								.then(Mono.fromCallable(() -> archive(context, destination, filename)).subscribeOn(scheduler))
								.onErrorResume(error -> closeAfterFailure(output, error, scheduler))),
				destination -> cleanupTemporary(destination, scheduler),
				(destination, error) -> cleanupTemporary(destination, scheduler),
				destination -> cleanupTemporary(destination, scheduler)
		).cache();
	}

	private static StoredFile archive(ArchiveContext context, Path destination, String filename) throws IOException {

		String storageKey = UlidCreator.getUlid()
		                               .toString();
		var strategy = context.strategyFor(destination, filename);
		Path archive = context.archivePath(storageKey, strategy);
		var output = Files.newOutputStream(archive, StandardOpenOption.CREATE_NEW);
		try (output) {
			strategy.write(destination, filename, output);
		} catch (IOException | RuntimeException ex) {
			try {
				Files.deleteIfExists(archive);
			} catch (IOException cleanup) {
				ex.addSuppressed(cleanup);
			}
			throw ex;
		}
		return FileChecksum.storedFile(new StorageReference(storageKey), archive, strategy);
	}

	private static void write(OutputStream output, ByteBuffer buffer) {
		try {
			byte[] bytes = new byte[buffer.remaining()];
			buffer.get(bytes);
			output.write(bytes);
		} catch (IOException ex) {
			throw new java.io.UncheckedIOException(ex);
		}
	}

	private static void close(OutputStream output) {
		try {
			output.close();
		} catch (IOException ex) {
			throw new java.io.UncheckedIOException(ex);
		}
	}

	private static <T> Mono<T> closeAfterFailure(OutputStream output, Throwable error, Scheduler scheduler) {
		return Mono.<Void>fromRunnable(() -> {
			try {
				output.close();
			} catch (IOException cleanup) {
				error.addSuppressed(cleanup);
			}
		}).subscribeOn(scheduler).then(Mono.error(error));
	}

	private static Mono<Void> cleanupTemporary(Path destination, Scheduler scheduler) {
		return Mono.<Void>fromRunnable(() -> {
			try {
				Files.deleteIfExists(destination);
			} catch (IOException ex) {
				log.warn("Failed to clean temporary upload {}", destination, ex);
			}
		}).subscribeOn(scheduler);
	}

}
