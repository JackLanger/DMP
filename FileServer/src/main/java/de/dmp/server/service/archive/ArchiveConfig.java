package de.dmp.server.service.archive;

import de.dmp.server.service.events.FileEvents;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
import org.springframework.scheduling.annotation.EnableScheduling;
import org.springframework.util.unit.DataSize;
import java.io.IOException;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;

@Configuration
@EnableScheduling
class ArchiveConfig {

	@Bean
	ArchiveStorageStrategy zipArchiveStorageStrategy() {
		return new ZipArchiveStorageStrategy();
	}

	@Bean(destroyMethod = "close")
	ArchiveStorage archiveStorage(
			@Value("${archive.upload:data/archive}") String uploadDir,
			@Value("${archive.workers:2}") int workers,
			List<ArchiveStorageStrategy> strategies) throws IOException {
		return new FileSystemArchiveStorage(Path.of(uploadDir), workers, strategies);
	}

	@Bean
	ResumableTransferService resumableTransferService(
			@Value("${archive.upload:data/archive}") String uploadDir,
			@Value("${archive.transfers.expiry:PT24H}") Duration expiry) throws IOException {
		return new ResumableTransferService(Path.of(uploadDir), expiry);
	}

	@Bean
	Archive archive(
			ArchiveStorage archiveStorage,
			ResumableTransferService transfers,
			FileEvents fileEvents,
			@Value("${archive.buffer-size:10MB}") DataSize bufferSize) {
		return new DefaultArchive(archiveStorage, transfers, bufferSize.toBytes(), fileEvents);
	}
}
