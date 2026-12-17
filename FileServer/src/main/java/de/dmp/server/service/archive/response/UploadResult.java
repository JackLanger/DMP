package de.dmp.server.service.archive.response;

import com.fasterxml.jackson.annotation.JsonSubTypes;
import com.fasterxml.jackson.annotation.JsonTypeInfo;

import java.util.UUID;

@JsonTypeInfo(use = JsonTypeInfo.Id.NAME, property = "state")
@JsonSubTypes({
        @JsonSubTypes.Type(value = UploadResult.Completed.class, name = "completed"),
        @JsonSubTypes.Type(value = UploadResult.InProgress.class, name = "inProgress")
})
public sealed interface UploadResult permits UploadResult.Completed, UploadResult.InProgress {

    record Completed(StoredFile storedFile) implements UploadResult {
    }

    record InProgress(UUID transferId, long offset, long length) implements UploadResult {
    }
}