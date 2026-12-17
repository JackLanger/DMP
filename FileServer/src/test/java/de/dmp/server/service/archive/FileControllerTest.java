package de.dmp.server.service.archive;


import de.dmp.server.data.dto.MetadataDto;
import de.dmp.server.data.Metadata;
import de.dmp.server.service.ReactiveMetadataService;
import de.dmp.server.service.events.FileEvents;
import de.dmp.server.controller.FileController;
import de.dmp.server.controller.ResumableUploadRequest;
import de.dmp.server.controller.UploadMetadataRequest;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.UploadResult;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Nested;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferUtils;
import org.springframework.core.io.ByteArrayResource;
import org.springframework.core.io.buffer.DefaultDataBufferFactory;
import org.springframework.http.HttpStatus;
import org.springframework.http.HttpHeaders;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.http.client.MultipartBodyBuilder;
import org.springframework.http.codec.multipart.FilePart;
import org.springframework.test.web.reactive.server.WebTestClient;
import org.springframework.web.reactive.function.BodyInserters;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Flux;

import java.io.IOException;
import java.io.UncheckedIOException;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.util.UUID;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;
import java.util.zip.ZipOutputStream;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.*;

class FileControllerTest {

	@TempDir
	Path uploadDir;

	private ReactiveMetadataService uploadMetadataService;
	private FileEvents fileEvents;

	private FileController controller;
	private FileSystemArchiveStorage archive;
	private ResumableTransferService transfers;


	private static MetadataDto metadata(UUID id, String name, String fileLocation) {

		return new MetadataDto(id, name, "description", fileLocation, Instant.now(), "FILE", Set.of());
	}


	private static FilePart filePart(String name, byte[] contents) {

		FilePart file = mock(FilePart.class);
		when(file.filename()).thenReturn(name);
		var headers = new HttpHeaders();
		headers.setContentLength(contents.length);
		when(file.headers()).thenReturn(headers);
		when(file.content()).thenAnswer(ignored -> Flux.just(DefaultDataBufferFactory.sharedInstance.wrap(contents.clone())));
		when(file.transferTo(any(Path.class))).thenAnswer(invocation -> Mono.fromRunnable(() -> {
			try {
				Files.write(invocation.getArgument(0), contents);
			} catch (IOException ex) {
				throw new UncheckedIOException(ex);
			}
		}));
		return file;
	}


	private static void writeArchive(Path path, byte[] contents) throws IOException {

		try (ZipOutputStream zip = new ZipOutputStream(Files.newOutputStream(path))) {
			zip.putNextEntry(new ZipEntry("report.txt"));
			zip.write(contents);
			zip.closeEntry();
		}
	}


	@SuppressWarnings("all")
	private static void writeArchive(Path path) throws IOException {

		try (ZipOutputStream ignored = new ZipOutputStream(Files.newOutputStream(path))) {
			// no touchy
		}
	}


	private static void assertArchiveContains(Path archive, byte[] expected) throws IOException {

		try (ZipInputStream zip = new ZipInputStream(Files.newInputStream(archive))) {
			assertNotNull(zip.getNextEntry());
			assertArrayEquals(expected, zip.readAllBytes());
		}
	}

	private long archiveCount() throws IOException {
		try (var files = Files.list(uploadDir)) {
			return files.filter(path -> path.getFileName().toString().endsWith(".zip")).count();
		}
	}


	@BeforeEach
	void setUp() throws IOException {

		uploadMetadataService = mock(ReactiveMetadataService.class);
		fileEvents = mock(FileEvents.class);
		when(uploadMetadataService.create(any())).thenAnswer(invocation -> {
			MetadataDto dto = invocation.getArgument(0);
			Metadata saved = new Metadata();
			saved.setId(dto.id());
			return Mono.just(saved);
		});
		when(uploadMetadataService.findById(any(UUID.class))).thenReturn(Mono.empty());
		when(uploadMetadataService.update(any(), any())).thenAnswer(invocation -> Mono.just(invocation.getArgument(0)));
		when(uploadMetadataService.deleteById(any(UUID.class))).thenReturn(Mono.empty());
		archive = new FileSystemArchiveStorage(uploadDir);
		transfers = new ResumableTransferService(uploadDir, Duration.ofHours(24));
		controller = new FileController(new DefaultArchive(archive, transfers, 10 * 1024 * 1024L, fileEvents),
				uploadMetadataService, fileEvents);
	}

	@AfterEach
	void tearDown() {

		archive.close();
	}

	@Nested
	class ListFiles {

		@Test
		void returnsAllMetadata() {

			List<MetadataDto> expected = List.of(metadata(UUID.randomUUID(), "report.pdf", "storage-key"));
			when(uploadMetadataService.findAll()).thenReturn(Flux.fromIterable(expected));

			assertEquals(expected, controller.listFiles().block(Duration.ofSeconds(5)));
			verify(uploadMetadataService).findAll();
		}

	}


	@Nested
	class ListFilesByTag {

		@Test
		void filtersMetadataByTagName() {

			List<MetadataDto> expected = List.of(metadata(UUID.randomUUID(), "report.pdf", "storage-key"));
			when(uploadMetadataService.findByTagName("research")).thenReturn(Flux.fromIterable(expected));

			assertEquals(expected, controller.listFilesByTag("research").block(Duration.ofSeconds(5)));
			verify(uploadMetadataService).findByTagName("research");
		}

	}


	@Nested
	class GetFileById {

		@Test
		void returnsMetadataForId() {

			UUID id = UUID.randomUUID();
			MetadataDto expected = metadata(id, "report.pdf", "storage-key");
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(expected));

			assertEquals(Optional.of(expected), controller.getFileById(id).block(Duration.ofSeconds(5)));
			verify(uploadMetadataService).findDtoById(id);
		}


		@Test
		void returnsEmptyWhenIdDoesNotExist() {

			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.empty());

			assertEquals(Optional.empty(), controller.getFileById(id).block(Duration.ofSeconds(5)));
			verify(uploadMetadataService).findDtoById(id);
		}

	}


	@Nested
	class Download {

		@Test
		void streamsDownloadThroughWebFlux() throws IOException {
			UUID id = UUID.randomUUID();
			byte[] contents = new byte[32768];
			new java.util.Random(1).nextBytes(contents);
			when(uploadMetadataService.findDtoById(id))
					.thenReturn(Mono.just(metadata(id, "report.txt", "webflux-key")));
			writeArchive(uploadDir.resolve("webflux-key.zip"), contents);

			WebTestClient.bindToController(controller).build()
					.get().uri("/files/{id}/download", id).exchange()
					.expectStatus().isOk()
					.expectHeader().contentType(MediaType.APPLICATION_OCTET_STREAM)
					.expectHeader().contentLength(contents.length)
					.expectBody(byte[].class).isEqualTo(contents);
		}

		@Test
		void readsDownloadContentOffTheCallingThread() {
			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id))
					.thenReturn(Mono.just(metadata(id, "report.txt", "key")));
			var readThread = new java.util.concurrent.atomic.AtomicReference<String>();
			var content = new ByteArrayResource("content".getBytes()) {
				@Override
				public java.io.InputStream getInputStream() throws IOException {
					readThread.set(Thread.currentThread().getName());
					return super.getInputStream();
				}
			};
			var mockedArchive = mock(Archive.class);
			when(mockedArchive.download(any())).thenReturn(Mono.just(
					new de.dmp.server.service.archive.response.ArchivedFile(content, content.contentLength())));
			var reactiveController = new FileController(mockedArchive, uploadMetadataService, fileEvents);
			DataBuffer data = reactiveController.download(id, null, null)
					.flatMap(response -> DataBufferUtils.join(response.getBody()))
					.subscribeOn(reactor.core.scheduler.Schedulers.parallel()).block(Duration.ofSeconds(5));
			assertNotNull(data);
			DataBufferUtils.release(data);
			assertTrue(readThread.get().startsWith("boundedElastic-"), readThread.get());
		}

		@Test
		void streamsFirstEntryOfArchiveWithDownloadHeaders() throws IOException {

			UUID id = UUID.randomUUID();
			byte[] contents = "file contents".getBytes();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(metadata(id, "report.txt", "archive-key")));
			writeArchive(uploadDir.resolve("archive-key.zip"), contents);

			ResponseEntity<Flux<DataBuffer>> response = controller.download(id, null, null)
			                                              .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.OK, response.getStatusCode());
			assertEquals(
					MediaType.APPLICATION_OCTET_STREAM,
					response.getHeaders()
					        .getContentType()
			            );
			assertEquals(
					contents.length,
					response.getHeaders()
					        .getContentLength()
			            );
			assertEquals(
					"report.txt",
					response.getHeaders()
					        .getContentDisposition()
					        .getFilename()
			            );
			assert response.getBody() != null;
			DataBuffer data = DataBufferUtils.join(response.getBody()).block(Duration.ofSeconds(5));
			assertNotNull(data);
			byte[] actual = new byte[data.readableByteCount()];
			data.read(actual);
			DataBufferUtils.release(data);
			assertArrayEquals(contents, actual);
			verify(uploadMetadataService).findDtoById(id);
		}

		@Test
		void returnsRequestedByteRange() throws IOException {
			UUID id = UUID.randomUUID();
			byte[] contents = "range contents".getBytes();
			when(uploadMetadataService.findDtoById(id))
					.thenReturn(Mono.just(metadata(id, "report.txt", "range-key")));
			writeArchive(uploadDir.resolve("range-key.zip"), contents);

			ResponseEntity<Flux<DataBuffer>> response = controller.download(id, "bytes=2-6", null)
					.block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.PARTIAL_CONTENT, response.getStatusCode());
			assertEquals("bytes 2-6/14", response.getHeaders().getFirst("Content-Range"));
			assertEquals(5, response.getHeaders().getContentLength());
			assert response.getBody() != null;
			DataBuffer data = DataBufferUtils.join(response.getBody()).block(Duration.ofSeconds(5));
			assertNotNull(data);
			byte[] actual = new byte[data.readableByteCount()];
			data.read(actual);
			DataBufferUtils.release(data);
			assertArrayEquals("nge c".getBytes(), actual);
		}


		@Test
		void returnsNotFoundWhenMetadataDoesNotExist() {

			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.empty());

			ResponseEntity<Flux<DataBuffer>> response = controller.download(id, null, null)
			                                              .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.NOT_FOUND, response.getStatusCode());
			verify(uploadMetadataService).findDtoById(id);
		}


		@Test
		void returnsNotFoundWhenArchiveIsMissing() {

			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(metadata(id, "report.txt", "missing-archive")));

			ResponseEntity<Flux<DataBuffer>> response = controller.download(id, null, null)
			                                              .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.NOT_FOUND, response.getStatusCode());
		}


		@Test
		void returnsNotFoundWhenArchiveIsEmpty() throws IOException {

			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(metadata(id, "report.txt", "empty-archive")));
			writeArchive(uploadDir.resolve("empty-archive.zip"));

			ResponseEntity<Flux<DataBuffer>> response = controller.download(id, null, null)
			                                              .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.NOT_FOUND, response.getStatusCode());
		}

		@Test
		void propagatesCorruptArchiveErrors() throws IOException {

			UUID id = UUID.randomUUID();
			when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(metadata(id, "report.txt", "bad-archive")));
			Files.writeString(uploadDir.resolve("bad-archive.zip"), "not a zip");

			Throwable failure = assertThrows(RuntimeException.class,
			                                 () -> controller.download(id, null, null)
			                                                 .block(Duration.ofSeconds(5)));
			assertInstanceOf(IOException.class, failure.getCause());
		}

	}


	@Nested
	class GetFilesByName {

		@Test
		void returnsMetadataMatchingNameQuery() {

			List<MetadataDto> expected = List.of(metadata(UUID.randomUUID(), "report.pdf", "storage-key"));
			when(uploadMetadataService.findByName("report.*")).thenReturn(Flux.fromIterable(expected));

			assertEquals(expected, controller.getFilesByName("report.*").block(Duration.ofSeconds(5)));
			verify(uploadMetadataService).findByName("report.*");
		}

	}

	@Test
	void deletesTheArchivedFileAndItsMetadata() throws Exception {
		UUID id = UUID.randomUUID();
		StoredFile stored = archive.store(
				Flux.just(ByteBuffer.wrap("delete me".getBytes())), "delete.txt")
				.block(Duration.ofSeconds(5));
		when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(
				metadata(id, "delete.txt", stored.reference().id())));

		ResponseEntity<Void> response = controller.delete(id).block(Duration.ofSeconds(5));

		assertNotNull(response);
		assertEquals(HttpStatus.NO_CONTENT, response.getStatusCode());
		assertNull(archive.retrieve(stored.reference()).block(Duration.ofSeconds(5)));
		verify(uploadMetadataService).deleteById(id);
		verify(fileEvents).deleted(id);
	}

	@Test
	void doesNotPublishWhenFileIsMissing() {
		UUID id = UUID.randomUUID();
		when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.empty());
		assertEquals(HttpStatus.NOT_FOUND, controller.delete(id).block(Duration.ofSeconds(5)).getStatusCode());
		verifyNoInteractions(fileEvents);
	}

	@Test
	void doesNotPublishWhenMetadataDeletionFails() {
		UUID id = UUID.randomUUID();
		Archive mockedArchive = mock(Archive.class);
		when(mockedArchive.delete(any())).thenReturn(Mono.empty());
		when(uploadMetadataService.findDtoById(id)).thenReturn(Mono.just(metadata(id, "file.txt", "key")));
		when(uploadMetadataService.deleteById(id)).thenReturn(Mono.error(new IllegalStateException("database failure")));
		FileController failingController = new FileController(mockedArchive, uploadMetadataService, fileEvents);
		assertThrows(IllegalStateException.class, () -> failingController.delete(id).block(Duration.ofSeconds(5)));
		verifyNoInteractions(fileEvents);
	}

	@Nested
	class ResumableUpload {

		@Test
		void resumesChunksAndCompletesTheDocumentOnlyOnce() throws Exception {
			byte[] contents = "resumable transfer".getBytes();
			String sha256 = java.util.HexFormat.of().formatHex(
					java.security.MessageDigest.getInstance("SHA-256").digest(contents));
			FileController transferController = new FileController(
					new DefaultArchive(archive, transfers, 0, fileEvents), uploadMetadataService, fileEvents);
			WebTestClient client = WebTestClient.bindToController(transferController).build();
			UploadResult.InProgress started = client.post().uri("/files")
					.contentType(MediaType.APPLICATION_JSON)
					.bodyValue(new ResumableUploadRequest("report.txt", contents.length, sha256,
							"description", "ARCHIVE", Set.of("research")))
					.exchange()
					.expectStatus().isCreated()
					.expectHeader().exists("Location")
					.expectBody(UploadResult.InProgress.class).returnResult().getResponseBody();
			assertNotNull(started);
			UUID id = started.transferId();
			byte[] firstChunk = java.util.Arrays.copyOfRange(contents, 0, 6);
			client.patch().uri("/files/transfers/{id}", id)
					.header(HttpHeaders.CONTENT_RANGE, "bytes 0-5/" + contents.length)
					.contentType(MediaType.APPLICATION_OCTET_STREAM)
					.bodyValue(firstChunk)
					.exchange()
					.expectStatus().isNoContent()
					.expectHeader().valueEquals("Upload-Offset", "6");
			client.patch().uri("/files/transfers/{id}", id)
					.header(HttpHeaders.CONTENT_RANGE, "bytes 0-5/" + contents.length)
					.contentType(MediaType.APPLICATION_OCTET_STREAM)
					.bodyValue(firstChunk)
					.exchange()
					.expectStatus().isNoContent();
			byte[] finalChunk = java.util.Arrays.copyOfRange(contents, 6, contents.length);
			client.patch().uri("/files/transfers/{id}", id)
					.header(HttpHeaders.CONTENT_RANGE, "bytes 6-" + (contents.length - 1) + "/" + contents.length)
					.contentType(MediaType.APPLICATION_OCTET_STREAM)
					.bodyValue(finalChunk)
					.exchange()
					.expectStatus().isNoContent()
					.expectHeader().valueEquals("Upload-Offset", Integer.toString(contents.length));

			StoredFile completed = client.post().uri("/files/transfers/{id}/complete", id)
					.exchange()
					.expectStatus().isOk()
					.expectBody(StoredFile.class).returnResult().getResponseBody();
			StoredFile retried = client.post().uri("/files/transfers/{id}/complete", id)
					.exchange()
					.expectStatus().isOk()
					.expectBody(StoredFile.class).returnResult().getResponseBody();
			assertNotNull(completed);
			assertEquals(id.toString(), completed.reference().id());
			assertEquals(completed, retried);
			assertArchiveContains(uploadDir.resolve(id + ".zip"), contents);
			var metadata = org.mockito.ArgumentCaptor.forClass(MetadataDto.class);
			verify(uploadMetadataService, times(1)).create(metadata.capture());
			assertEquals("ARCHIVE", metadata.getValue().fileType());
			verify(fileEvents, times(1)).uploaded(id);
		}

	}

	@Nested
	class Upload {

		@Test
		void acceptsMultipartThroughWebFlux() throws IOException {
			byte[] contents = "multipart upload".getBytes();
			MultipartBodyBuilder body = new MultipartBodyBuilder();
			body.part("file", new ByteArrayResource(contents) {
				@Override public String getFilename() {
					return "report.txt";
				}
			});
			body.part("metadata", "{\"description\":\"description\",\"fileType\":\"ARCHIVE\",\"tags\":[\"research\"],\"size\":"
					+ contents.length + "}")
			    .contentType(MediaType.APPLICATION_JSON);

			UploadResult.Completed completed = WebTestClient.bindToController(controller).build()
					.post().uri("/files")
					.contentType(MediaType.MULTIPART_FORM_DATA)
					.body(BodyInserters.fromMultipartData(body.build()))
					.exchange()
					.expectStatus().isCreated()
					.expectBody(UploadResult.Completed.class).returnResult().getResponseBody();

			assertNotNull(completed);
			String key = completed.storedFile().reference().id();
			assertArchiveContains(uploadDir.resolve(key + ".zip"), contents);
			var created = org.mockito.ArgumentCaptor.forClass(MetadataDto.class);
			verify(uploadMetadataService).create(created.capture());
			verify(fileEvents).uploaded(created.getValue().id());
			assertEquals("report.txt", created.getValue().name());
			assertEquals("ARCHIVE", created.getValue().fileType());
			assertEquals(Set.of("research"), created.getValue().tags());
		}

		@Test
		void createsMetadataAndArchiveForNewUpload() throws IOException {

			byte[] contents = "upload contents".getBytes();
			FilePart file = filePart("report.txt", contents);
			UploadMetadataRequest request = new UploadMetadataRequest(null, "description", "FILE", Set.of("research"));

			ResponseEntity<UploadResult> response = controller.upload(file, request)
			                                            .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.CREATED, response.getStatusCode());
			assertInstanceOf(UploadResult.Completed.class, response.getBody());
			String key = ((UploadResult.Completed) response.getBody()).storedFile().reference().id();
			var created = org.mockito.ArgumentCaptor.forClass(MetadataDto.class);
			verify(uploadMetadataService).create(created.capture());
			assertEquals(
					"report.txt",
					created.getValue()
					       .name()
			            );
			assertEquals(
					"description",
					created.getValue()
					       .description()
			            );
			assertEquals(
					Set.of("research"),
					created.getValue()
					       .tags()
			            );
			assertArchiveContains(uploadDir.resolve(key + ".zip"), contents);
			assertEquals(1, archiveCount());
			verify(uploadMetadataService, never()).update(any(), any());
		}


		@Test
		void updatesMetadataAndRemovesReplacedArchive() throws IOException {

			UUID id = UUID.randomUUID();
			byte[] contents = "replacement contents".getBytes();
			FilePart file = filePart("replacement.txt", contents);
			Metadata oldMetadata = new Metadata();
			oldMetadata.setId(id);
			oldMetadata.setFileLocation("old-storage-key");
			when(uploadMetadataService.findById(id)).thenReturn(Mono.just(oldMetadata));
			Files.createFile(uploadDir.resolve("old-storage-key.zip"));

			ResponseEntity<UploadResult> response = controller.upload(
					                                            file,
					                                            new UploadMetadataRequest(id, "updated description", "FILE", Set.of("updated"))
			                                                   )
			                                            .block(Duration.ofSeconds(5));

			assertNotNull(response);
			assertEquals(HttpStatus.CREATED, response.getStatusCode());
			String key = ((UploadResult.Completed) response.getBody()).storedFile().reference().id();
			var updated = org.mockito.ArgumentCaptor.forClass(MetadataDto.class);
			verify(uploadMetadataService).update(eq(oldMetadata), updated.capture());
			assertEquals(
					"replacement.txt",
					updated.getValue()
					       .name()
			            );
			assertEquals(
					"updated description",
					updated.getValue()
					       .description()
			            );
			assertEquals(
					Set.of("updated"),
					updated.getValue()
					       .tags()
			            );
			assertFalse(Files.exists(uploadDir.resolve("old-storage-key.zip")));
			assertArchiveContains(uploadDir.resolve(key + ".zip"), contents);
			verify(uploadMetadataService, never()).create(any());
		}

		@Test
		void removesNewArchiveIfMetadataPersistenceFails() throws IOException {

			FilePart file = filePart("report.txt", "contents".getBytes());
			doReturn(Mono.error(new IllegalStateException("metadata failed"))).when(uploadMetadataService).create(any());

			assertThrows(IllegalStateException.class, () -> controller.upload(
					                                                          file, new UploadMetadataRequest(null, "description", "FILE", Set.of())
			                                                                 )
			                                                          .block(Duration.ofSeconds(5)));
			assertEquals(0, archiveCount());
			verifyNoInteractions(fileEvents);
		}

		@Test
		void doesNotPersistMetadataWhenTransferFails() throws IOException {

			FilePart file = mock(FilePart.class);
			when(file.transferTo(any(Path.class))).thenReturn(Mono.error(new IOException("transfer failed")));

			assertThrows(RuntimeException.class, () -> controller.upload(
					                                                     file, new UploadMetadataRequest(null, "description", "FILE", Set.of())
			                                                            )
			                                                     .block(Duration.ofSeconds(5)));
			verify(uploadMetadataService, never()).create(any());
			assertEquals(0, archiveCount());
		}

		@Test
		void preservesReplacedArchiveWhenMetadataUpdateFails() throws IOException {

			UUID id = UUID.randomUUID();
			Files.writeString(uploadDir.resolve("old-storage-key.zip"), "old archive");
			Metadata oldMetadata = new Metadata();
			oldMetadata.setId(id);
			oldMetadata.setFileLocation("old-storage-key");
			when(uploadMetadataService.findById(id)).thenReturn(Mono.just(oldMetadata));
			doReturn(Mono.error(new IllegalStateException("metadata failed"))).when(uploadMetadataService).update(eq(oldMetadata), any());

			assertThrows(IllegalStateException.class, () -> controller.upload(
					                                                          filePart("replacement.txt", "contents".getBytes()),
					                                                          new UploadMetadataRequest(id, "description", "FILE", Set.of())
			                                                                 )
			                                                          .block(Duration.ofSeconds(5)));
			assertEquals("old archive", Files.readString(uploadDir.resolve("old-storage-key.zip")));
			assertEquals(1, archiveCount());
		}

	}

}
