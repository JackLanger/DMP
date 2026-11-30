package de.dmp.server.service;

import de.dmp.server.service.archive.ArchiveService;
import de.dmp.server.service.archive.DefaultArchiveFacade;
import de.dmp.server.service.archive.request.ChunkRequest;
import de.dmp.server.service.archive.request.UploadRequest;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;
import de.dmp.server.service.archive.response.UploadResult;
import de.dmp.server.service.transfer.ResumableTransferService;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import reactor.core.publisher.Flux;

import java.nio.ByteBuffer;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.time.Duration;
import java.util.HexFormat;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;

class ArchiveFacadeTest {

	@TempDir
	Path uploadDir;

	private ArchiveService archive;
	private DefaultArchiveFacade facade;

	@BeforeEach
	void setUp() throws Exception {
		archive = new ArchiveService(uploadDir);
		facade = new DefaultArchiveFacade(
				archive, new ResumableTransferService(uploadDir, Duration.ofHours(1)), 4);
	}

	@AfterEach
	void tearDown() {
		archive.close();
	}

	@Test
	void usesBufferedStorageAtTheExactThreshold() throws Exception {
		byte[] content = "four".getBytes();
		String checksum = checksum(content);
		UploadRequest request = new UploadRequest(
				"file.txt", content.length, checksum, "description", "FILE", Set.of(),
				Flux.just(ByteBuffer.wrap(content)));

		UploadResult result = facade.upload(request).block(Duration.ofSeconds(5));

		UploadResult.Completed completed = assertInstanceOf(UploadResult.Completed.class, result);
		assertEquals(content.length, completed.storedFile().size());
		assertEquals(checksum, completed.storedFile().checksum());
		assertArrayEquals(content, read(completed.storedFile()));
	}

	@Test
	void usesBufferedStorageBelowTheThreshold() throws Exception {
		byte[] content = "one".getBytes();
		UploadRequest request = new UploadRequest(
				"file.txt", content.length, null, "description", "FILE", Set.of(),
				Flux.just(ByteBuffer.wrap(content)));

		UploadResult.Completed completed = assertInstanceOf(
				UploadResult.Completed.class, facade.upload(request).block(Duration.ofSeconds(5)));

		assertEquals(content.length, completed.storedFile().size());
		assertArrayEquals(content, read(completed.storedFile()));
	}

	@Test
	void usesResumableStorageAboveTheThresholdAndCompletesThroughTheFacade() throws Exception {
		byte[] content = "large!".getBytes();
		String checksum = checksum(content);
		UploadRequest request = new UploadRequest(
				"large.txt", content.length, checksum, "description", "FILE", Set.of(), null);

		UploadResult.InProgress started = assertInstanceOf(
				UploadResult.InProgress.class, facade.upload(request).block(Duration.ofSeconds(5)));
		assertEquals(0, started.offset());
		assertEquals(content.length, started.length());
		assertEquals(0, facade.getStatus(started.transferId()).block(Duration.ofSeconds(5)).offset());

		int split = 3;
		assertEquals(split, facade.appendChunk(started.transferId(), new ChunkRequest(
				0, split - 1, content.length, java.util.Arrays.copyOfRange(content, 0, split)))
				.block(Duration.ofSeconds(5)).offset());
		assertEquals(content.length, facade.appendChunk(started.transferId(), new ChunkRequest(
				split, content.length - 1, content.length,
				java.util.Arrays.copyOfRange(content, split, content.length)))
				.block(Duration.ofSeconds(5)).offset());

		StoredFile stored = facade.complete(started.transferId()).block(Duration.ofSeconds(5));
		assertNotNull(stored);
		assertEquals(started.transferId().toString(), stored.reference().id());
		assertEquals(checksum, stored.checksum());
		assertArrayEquals(content, read(stored));
		assertEquals(stored, facade.complete(started.transferId()).block(Duration.ofSeconds(5)));
	}

	private byte[] read(StoredFile stored) throws Exception {
		try (var input = facade.download(stored.reference()).block(Duration.ofSeconds(5)).content().getInputStream()) {
			return input.readAllBytes();
		}
	}

	private String checksum(byte[] bytes) throws Exception {
		return HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(bytes));
	}
}
