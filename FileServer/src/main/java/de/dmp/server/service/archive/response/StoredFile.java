package de.dmp.server.service.archive.response;

public record StoredFile(
    StorageReference reference,
    long size,
    String checksum
) {}