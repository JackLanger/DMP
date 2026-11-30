package de.dmp.server.service.archive;

import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;

@FunctionalInterface
interface ArchiveOperation<T> {

	/**
	 * Creates a reactive operation, scheduling blocking archive I/O on the supplied scheduler.
	 */
	Mono<T> execute(ArchiveContext context, Scheduler scheduler);

}
