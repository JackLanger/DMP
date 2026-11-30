package de.dmp.server.service.archive.response;

import java.util.UUID;

public record UploadStatus(
    UUID id,
    long offset,
    long length,
    boolean completed
) {   
}