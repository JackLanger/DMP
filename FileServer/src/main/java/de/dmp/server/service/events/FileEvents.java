package de.dmp.server.service.events;

import java.util.UUID;

public interface FileEvents {
	void uploaded(UUID id);
	void deleted(UUID id);
}
