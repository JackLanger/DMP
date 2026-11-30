package de.dmp.server.service.archive.request;

import org.reactivestreams.Publisher;

import java.nio.ByteBuffer;
import java.util.Set;

public record UploadRequest(
    String filename,
    long size,
    String checksum,
    String description,
    String fileType,
    Set<String> tags,
    Publisher<ByteBuffer> content
) {
}