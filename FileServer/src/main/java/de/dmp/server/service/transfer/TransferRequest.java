package de.dmp.server.service.transfer;

import java.util.Set;

public record TransferRequest(
		String filename,
		long size,
		String checksum,
		String description,
		String fileType,
		Set<String> tags
) {
}
