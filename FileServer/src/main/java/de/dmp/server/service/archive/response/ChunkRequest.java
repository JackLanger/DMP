package de.dmp.server.service.archive.response;

public record ChunkRequest(
    long start,
    long end,
    long total,
    byte[] content
) {}