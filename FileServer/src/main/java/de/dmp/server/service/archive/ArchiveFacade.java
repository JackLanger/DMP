package de.dmp.server.service.archive;

import java.util.UUID;
import de.dmp.server.service.archive.request.UploadRequest;
import de.dmp.server.service.archive.request.ChunkRequest;
import de.dmp.server.service.archive.response.UploadResult;
import de.dmp.server.service.archive.response.UploadStatus;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.ArchivedFile;
import de.dmp.server.service.archive.response.StorageReference;
import reactor.core.publisher.Mono;

public interface ArchiveFacade {

    Mono<UploadResult> upload(UploadRequest request);

    Mono<UploadStatus> getStatus(UUID id);

    Mono<UploadStatus> appendChunk(UUID id, ChunkRequest request);

    Mono<StoredFile> complete(UUID id);

    Mono<ArchivedFile> download(StorageReference reference);

    Mono<Void> delete(StorageReference reference);

    Mono<Void> cancel(UUID id);
    
}
