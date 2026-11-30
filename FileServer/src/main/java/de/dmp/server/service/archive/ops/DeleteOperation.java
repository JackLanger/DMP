package de.dmp.server.service.archive.ops;

import de.dmp.server.service.archive.ArchiveContext;
import de.dmp.server.service.archive.response.StorageReference;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;

import java.nio.file.Files;

public record DeleteOperation(StorageReference reference) implements ArchiveOperation<Void> {

	@Override
	public Mono<Void> execute(ArchiveContext context, Scheduler scheduler) {
		return Mono.fromCallable(() -> {
			var archive = context.findArchive(reference.id());
			return archive.isPresent() && Files.deleteIfExists(archive.get().path());
		})
				.subscribeOn(scheduler).then();
	}

}
