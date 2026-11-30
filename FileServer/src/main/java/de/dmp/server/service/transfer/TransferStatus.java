package de.dmp.server.service.transfer;

import java.time.Instant;
import java.util.UUID;

public record TransferStatus(UUID transferId, long offset, long length, Instant expiresAt, boolean completed) {
}
