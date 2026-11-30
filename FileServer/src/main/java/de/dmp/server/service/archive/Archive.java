package de.dmp.server.service.archive;

import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;

import org.reactivestreams.Publisher;
import reactor.core.publisher.Mono;

import java.nio.file.Path;

public interface Archive extends AutoCloseable {

	Path getUploadDir();

	Mono<StoredFile> store(Publisher<java.nio.ByteBuffer> content, String filename);

	Mono<StoredFile> store(Path source, String filename, StorageReference reference);

	Mono<Void> delete(StorageReference reference);

	Mono<ArchivedFile> retrieve(StorageReference reference);

}
