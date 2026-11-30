package de.dmp.server.service.archive.request;

public record ChunkRequest(
    long start,
    long end,
    long total,
    byte[] content
) {}