package de.dmp.server.service.archive.ops;

import de.dmp.server.service.archive.ArchiveStorageStrategy;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;

import java.io.IOException;
import java.io.InputStream;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HexFormat;
import java.util.Optional;

final class FileChecksum {

	private FileChecksum() {
	}

	static StoredFile storedFile(
			StorageReference reference, Path archive, ArchiveStorageStrategy strategy) throws IOException {
		try {
			MessageDigest digest = MessageDigest.getInstance("SHA-256");
			Optional<ArchivedFile> archived = strategy.read(archive);
			if (archived.isEmpty()) throw new IOException("Stored archive has no readable content");
			long size = 0;
			try (InputStream input = archived.get().content().getInputStream()) {
				byte[] buffer = new byte[8192];
				for (int count; (count = input.read(buffer)) != -1; ) {
					digest.update(buffer, 0, count);
					size += count;
				}
			}
			return new StoredFile(reference, size, HexFormat.of().formatHex(digest.digest()));
		} catch (NoSuchAlgorithmException ex) {
			throw new IllegalStateException("SHA-256 is unavailable", ex);
		}
	}
}
