package de.dmp.server.service.archive;

import java.time.Instant;
import java.util.UUID;

record TransferStatus(UUID transferId, long offset, long length, Instant expiresAt, boolean completed) {
}
