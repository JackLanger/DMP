package de.dmp.server.service;

import de.dmp.server.service.archive.ArchiveService;
import de.dmp.server.service.archive.ArchiveContext;
import de.dmp.server.service.archive.ArchiveStorageStrategy;
import de.dmp.server.service.archive.ZipArchiveStorageStrategy;
import de.dmp.server.service.archive.ops.ArchiveOperation;
import de.dmp.server.service.archive.ops.DeleteOperation;
import de.dmp.server.service.archive.ops.RetrieveOperation;
import de.dmp.server.service.archive.ops.StoreOperation;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StorageReference;

import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Sinks;
import reactor.core.scheduler.Schedulers;

import java.io.IOException;
import java.io.OutputStream;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Set;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

class ArchiveServiceTest {

	@TempDir
	Path uploadDir;
	private ArchiveService archive;

	@BeforeEach
	void setUp() throws IOException {

		archive = new ArchiveService(uploadDir);
	}

	@AfterEach
	void tearDown() {

		archive.close();
	}

	private Flux<ByteBuffer> content(byte[] contents) {
		return Flux.just(ByteBuffer.wrap(contents));
	}

	@Test
	void storesAndRetrievesArchives() throws Exception {

		byte[] contents = "archive contents".getBytes();
		String firstKey = archive.store(content(contents), "file.txt").block(Duration.ofSeconds(5)).reference().id();
		String secondKey = archive.store(content(contents), "file.txt").block(Duration.ofSeconds(5)).reference().id();
		assertNotEquals(firstKey, secondKey);

		for (String key : Set.of(firstKey, secondKey)) {
			StorageReference reference = new StorageReference(key);
			ArchivedFile result = archive.retrieve(reference).block(Duration.ofSeconds(5));
			assertNotNull(result);
			assertEquals(contents.length, result.size());
			try (var input = result.content()
			                       .getInputStream()) {
				assertArrayEquals(contents, input.readAllBytes());
			}
			archive.delete(reference).block(Duration.ofSeconds(5));
			assertNull(archive.retrieve(reference).block(Duration.ofSeconds(5)));
		}
		try (var files = Files.list(uploadDir)) {
			assertEquals(0, files.count());
		}
	}

	@Test
	void storesCompletedTransferIdempotentlyAndVerifiesContent() throws Exception {
		byte[] contents = "resumable contents".getBytes();
		Path source = uploadDir.resolve("completed.part");
		Files.write(source, contents);
		String key = java.util.UUID.randomUUID().toString();

		assertEquals(key, archive.store(source, "report.txt", new StorageReference(key)).block(Duration.ofSeconds(5))
				.reference().id());
		assertEquals(key, archive.store(source, "report.txt", new StorageReference(key)).block(Duration.ofSeconds(5))
				.reference().id());

		StorageReference reference = new StorageReference(key);
		ArchivedFile result = archive.retrieve(reference).block(Duration.ofSeconds(5));
		assertNotNull(result);
		assertEquals(java.util.HexFormat.of().formatHex(
				java.security.MessageDigest.getInstance("SHA-256").digest(contents)), result.sha256());
		try (var input = result.content().getInputStream()) {
			assertArrayEquals(contents, input.readAllBytes());
		}

		Files.writeString(source, "different contents");
		assertThrows(RuntimeException.class,
				() -> archive.store(source, "report.txt", reference).block(Duration.ofSeconds(5)));
		try (var input = archive.retrieve(reference).block(Duration.ofSeconds(5)).content().getInputStream()) {
			assertArrayEquals(contents, input.readAllBytes());
		}
	}

		@Test
		void strategiesHandleBothUploadPathsAndExistingZipArchives() throws Exception {
			var raw = new ArchiveStorageStrategy() {
				@Override public String extension() { return ".raw"; }
				@Override public boolean supports(Path source, String filename) {
					return filename.endsWith(".raw") || Files.isDirectory(source);
				}
				@Override public void write(Path source, String entryName, OutputStream output) throws IOException {
					Files.copy(Files.isDirectory(source) ? source.resolve("child") : source, output);
				}
				@Override public boolean matches(Path stored, Path source, String entryName) throws IOException {
					return Files.mismatch(stored, Files.isDirectory(source) ? source.resolve("child") : source) == -1;
				}
				@Override public Optional<ArchivedFile> read(Path stored) throws IOException {
					return Optional.of(new ArchivedFile(new org.springframework.core.io.FileSystemResource(stored), Files.size(stored)));
				}
			};
			try (var service = new ArchiveService(uploadDir, 1, List.of(raw, new ZipArchiveStorageStrategy()))) {
				byte[] contents = "raw data".getBytes();
				String multipartKey = service.store(content(contents), "file.raw").block(Duration.ofSeconds(5))
						.reference().id();
				assertTrue(Files.exists(uploadDir.resolve(multipartKey + ".raw")));
				try (var input = service.retrieve(new StorageReference(multipartKey)).block(Duration.ofSeconds(5))
						.content().getInputStream()) {
					assertArrayEquals(contents, input.readAllBytes());
				}

				Path source = uploadDir.resolve("source");
				Files.write(source, contents);
				assertEquals("transfer", service.store(source, "file.raw", new StorageReference("transfer"))
						.block(Duration.ofSeconds(5)).reference().id());
				assertEquals("transfer", service.store(source, "file.raw", new StorageReference("transfer"))
						.block(Duration.ofSeconds(5)).reference().id());
				Files.writeString(source, "different");
				assertThrows(RuntimeException.class, () -> service.store(
						source, "file.raw", new StorageReference("transfer")).block(Duration.ofSeconds(5)));

				Path directory = Files.createDirectory(uploadDir.resolve("directory"));
				Files.write(directory.resolve("child"), contents);
				assertEquals("directory-key", service.store(directory, "directory", new StorageReference("directory-key"))
						.block(Duration.ofSeconds(5)).reference().id());
				try (var input = service.retrieve(new StorageReference("directory-key")).block(Duration.ofSeconds(5))
						.content().getInputStream()) {
					assertArrayEquals(contents, input.readAllBytes());
				}

				try (var zip = new ZipOutputStream(Files.newOutputStream(uploadDir.resolve("legacy.zip")))) {
					zip.putNextEntry(new ZipEntry("old.txt"));
					zip.write(contents);
					zip.closeEntry();
				}
				try (var input = service.retrieve(new StorageReference("legacy")).block(Duration.ofSeconds(5))
						.content().getInputStream()) {
					assertArrayEquals(contents, input.readAllBytes());
				}
				service.delete(new StorageReference(multipartKey)).block(Duration.ofSeconds(5));
				assertFalse(Files.exists(uploadDir.resolve(multipartKey + ".raw")));
				service.delete(new StorageReference("legacy")).block(Duration.ofSeconds(5));
				assertFalse(Files.exists(uploadDir.resolve("legacy.zip")));
			}
		}

		@Test
		void rejectsAmbiguousAndDuplicateStorageFormats() throws Exception {
			assertThrows(IllegalArgumentException.class, () -> new ArchiveContext(uploadDir,
					List.of(new ZipArchiveStorageStrategy(), new ZipArchiveStorageStrategy())));
			var first = new ZipArchiveStorageStrategy();
			ArchiveStorageStrategy second = new ArchiveStorageStrategy() {
				@Override public String extension() { return ".other"; }
				@Override public boolean supports(Path source, String filename) { return false; }
				@Override public void write(Path source, String name, OutputStream output) { throw new UnsupportedOperationException(); }
				@Override public boolean matches(Path stored, Path source, String name) { throw new UnsupportedOperationException(); }
				@Override public Optional<ArchivedFile> read(Path stored) { throw new UnsupportedOperationException(); }
			};
			var context = new ArchiveContext(uploadDir, List.of(first, second));
			Files.createFile(uploadDir.resolve("duplicate.zip"));
			Files.createFile(uploadDir.resolve("duplicate.other"));
			assertThrows(IOException.class, () -> context.findArchive("duplicate"));
		}

	@Test
	void transferFailuresAreReportedAndTemporaryFilesRemoved() throws Exception {

		assertThrows(IllegalStateException.class, () -> archive.store(
				Flux.error(new IllegalStateException("transfer failed")), "failure.txt").block(Duration.ofSeconds(5)));
		try (var files = Files.list(uploadDir)) {
			assertEquals(0, files.count());
		}
	}

	@Test
	void reactiveStoreTransfersOnceAndRetrievesArchive() throws Exception {

		byte[] contents = "reactive archive contents".getBytes();
		var subscriptions = new java.util.concurrent.atomic.AtomicInteger();
		Flux<ByteBuffer> source = Flux.defer(() -> {
			subscriptions.incrementAndGet();
			return content(contents);
		});
		var result = archive.store(source, "file.txt");
		assertEquals(0, subscriptions.get());

		String key = result.subscribeOn(Schedulers.parallel()).block(Duration.ofSeconds(5)).reference().id();
		assertEquals(key, result.block(Duration.ofSeconds(5)).reference().id());
		assertEquals(1, subscriptions.get());
		try (var input = archive.retrieve(new StorageReference(key)).block(Duration.ofSeconds(5)).content().getInputStream()) {
			assertArrayEquals(contents, input.readAllBytes());
		}
		try (var files = Files.list(uploadDir)) {
			assertEquals(Set.of(key + ".zip"), files.map(path -> path.getFileName().toString())
			                                         .collect(java.util.stream.Collectors.toSet()));
		}
	}

	@Test
	void reactiveTransferFailureCleansTemporaryFile() throws Exception {

		var failure = new IllegalStateException("transfer failed");
		Flux<ByteBuffer> source = Flux.concat(content("partial upload".getBytes()), Flux.error(failure));
		IllegalStateException actual = assertThrows(IllegalStateException.class,
				() -> archive.store(source, "file.txt").block(Duration.ofSeconds(5)));
		assertSame(failure, actual);
		try (var files = Files.list(uploadDir)) {
			assertEquals(0, files.count());
		}
	}

	@Test
	void cancellingSubscriberDoesNotInterruptTransferOrCleanFileEarly() throws Exception {

		Sinks.Many<ByteBuffer> transfer = Sinks.many().unicast().onBackpressureBuffer();
		CountDownLatch subscribed = new CountDownLatch(1);
		Flux<ByteBuffer> source = Flux.defer(() -> {
			subscribed.countDown();
			return transfer.asFlux();
		});
		var result = archive.store(source, "file.txt");
		var subscription = result.subscribe();
		assertTrue(subscribed.await(5, TimeUnit.SECONDS));
		subscription.dispose();
		byte[] contents = "completed after cancellation".getBytes();
		assertEquals(Sinks.EmitResult.OK, transfer.tryEmitNext(ByteBuffer.wrap(contents)));
		assertEquals(Sinks.EmitResult.OK, transfer.tryEmitComplete());

		String key = result.block(Duration.ofSeconds(5)).reference().id();
		try (var input = archive.retrieve(new StorageReference(key)).block(Duration.ofSeconds(5)).content().getInputStream()) {
			assertArrayEquals(contents, input.readAllBytes());
		}
	}

	@Test
	void corruptArchiveErrorsPropagateFromRetrieve() throws Exception {

		Files.writeString(uploadDir.resolve("bad.zip"), "not a zip");
		RuntimeException failure = assertThrows(RuntimeException.class,
				() -> archive.retrieve(new StorageReference("bad")).block(Duration.ofSeconds(5)));
		assertInstanceOf(IOException.class, failure.getCause());
	}

	@Test
	void retrievesFirstEntryLazilyAndClosesItsStream() throws Exception {

		Path path = uploadDir.resolve("multiple.zip");
		try (var zip = new ZipOutputStream(Files.newOutputStream(path))) {
			zip.putNextEntry(new ZipEntry("first.txt"));
			zip.write("first".getBytes());
			zip.closeEntry();
			zip.putNextEntry(new ZipEntry("second.txt"));
			zip.write("second".getBytes());
			zip.closeEntry();
		}
		ArchivedFile result = archive.retrieve(new StorageReference("multiple")).block(Duration.ofSeconds(5));
		assertNotNull(result);
		assertEquals(5, result.size());
		var input = result.content()
		                  .getInputStream();
		assertArrayEquals("first".getBytes(), input.readAllBytes());
		input.close();
		assertThrows(IOException.class, input::read);
	}

	@Test
	void missingAndEmptyArchivesReturnEmptyResults() throws Exception {

		assertNull(archive.retrieve(new StorageReference("missing")).block(Duration.ofSeconds(5)));
		try (var zip = new ZipOutputStream(Files.newOutputStream(uploadDir.resolve("empty.zip")))) {
			zip.finish();
		}
		assertNull(archive.retrieve(new StorageReference("empty")).block(Duration.ofSeconds(5)));
	}

	@Test
	void openingRetrievedContentReportsArchiveRemoval() throws Exception {

		String key = archive.store(content("content".getBytes()), "file.txt").block(Duration.ofSeconds(5))
				.reference().id();
		StorageReference reference = new StorageReference(key);
		ArchivedFile result = archive.retrieve(reference).block(Duration.ofSeconds(5));
		assertNotNull(result);
		archive.delete(reference).block(Duration.ofSeconds(5));
		assertThrows(IOException.class, () -> result.content()
		                                            .getInputStream());
	}

	@Test
	void rejectsPathsOutsideArchiveDirectory() {

		RuntimeException failure = assertThrows(RuntimeException.class,
				() -> archive.delete(new StorageReference("../outside")).block(Duration.ofSeconds(5)));
		assertInstanceOf(IOException.class, failure.getCause());
	}

	@Test
	void deletesOnlyOnSubscription() throws Exception {
		Path path = uploadDir.resolve("lazy.zip");
		Files.createFile(path);
		Mono<Void> deletion = archive.delete(new StorageReference("lazy"));
		assertTrue(Files.exists(path));
		deletion.block(Duration.ofSeconds(5));
		assertFalse(Files.exists(path));
	}

	@Test
	void rejectsInvalidWorkerCount() {
		assertThrows(IllegalArgumentException.class, () -> new ArchiveService(uploadDir, 0));
	}

	@Test
	void operationsShareTheReactiveContract() throws Exception {
		var context = ArchiveContext.create(uploadDir);
		var scheduler = Schedulers.newBoundedElastic(1, 10, "archive-test");
		try {
			ArchiveOperation<de.dmp.server.service.archive.response.StoredFile> store =
					new StoreOperation(content("content".getBytes()), "file.txt");
			var stored = store.execute(context, scheduler).block(Duration.ofSeconds(5));
			assertNotNull(stored);
			ArchiveOperation<ArchivedFile> retrieve = new RetrieveOperation(
					stored.reference());
			ArchivedFile result = retrieve.execute(context, scheduler).block(Duration.ofSeconds(5));
			assertNotNull(result);
			try (var input = result.content().getInputStream()) {
				assertArrayEquals("content".getBytes(), input.readAllBytes());
			}
			ArchiveOperation<Void> delete = new DeleteOperation(stored.reference());
			delete.execute(context, scheduler).block(Duration.ofSeconds(5));
			assertNull(retrieve.execute(context, scheduler).block(Duration.ofSeconds(5)));
		} finally {
			scheduler.dispose();
		}
	}

}
