package de.dmp.server.service.archive.ops;

import de.dmp.server.service.archive.ArchiveContext;
import de.dmp.server.service.archive.response.StoredFile;
import de.dmp.server.service.archive.response.StorageReference;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;

public record StorePathOperation(Path source, String filename, StorageReference reference) implements ArchiveOperation<StoredFile> {

    @Override
    public Mono<StoredFile> execute(ArchiveContext context, Scheduler scheduler) {
        return Mono.fromCallable(() -> archive(context))
                .subscribeOn(scheduler);
    }

    private StoredFile archive(ArchiveContext context) throws IOException {
        String storageKey = reference.id();
        var existing = context.findArchive(storageKey);
        if (existing.isPresent()) {
            var archive = existing.get();
            if (!archive.strategy().matches(archive.path(), source, filename)) {
                throw new java.nio.file.FileAlreadyExistsException(archive.path().toString());
            }
            return FileChecksum.storedFile(reference, archive.path(), archive.strategy());
        }
        var strategy = context.strategyFor(source, filename);
        Path destination = context.archivePath(storageKey, strategy);
        Path temporary = Files.createTempFile(context.uploadDir(), "tmp", ".archive");
        try {

            try (var output = Files.newOutputStream(temporary, StandardOpenOption.TRUNCATE_EXISTING)) {
                strategy.write(source, filename, output);
            }

            existing = context.findArchive(storageKey);
            if (existing.isPresent()) {
                var archive = existing.get();
                if (!archive.strategy().matches(archive.path(), source, filename)) {
                    throw new java.nio.file.FileAlreadyExistsException(archive.path().toString());
                }
                Files.deleteIfExists(temporary);
                return FileChecksum.storedFile(reference, archive.path(), archive.strategy());
            }

            try {
                Files.move(temporary, destination, StandardCopyOption.ATOMIC_MOVE);
            } catch (java.nio.file.AtomicMoveNotSupportedException ex) {
                Files.move(temporary, destination);
            } catch (java.nio.file.FileAlreadyExistsException ex) {
                if (!strategy.matches(destination, source, filename)) throw ex;
                Files.deleteIfExists(temporary);
            }

            return FileChecksum.storedFile(reference, destination, strategy);
        } catch (IOException | RuntimeException ex) {
            try {
                Files.deleteIfExists(temporary);
            } catch (IOException cleanup) {
                ex.addSuppressed(cleanup);
            }
            throw ex;
        }
    }

}
