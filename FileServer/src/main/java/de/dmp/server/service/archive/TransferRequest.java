package de.dmp.server.service.archive;

import java.util.Set;

record TransferRequest(
		String filename,
		long size,
		String checksum,
		String description,
		String fileType,
		Set<String> tags
) {
}
