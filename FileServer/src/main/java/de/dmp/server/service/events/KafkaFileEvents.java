package de.dmp.server.service.events;

import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Properties;
import java.util.UUID;

import lombok.extern.slf4j.Slf4j;
import org.apache.kafka.clients.producer.KafkaProducer;
import org.apache.kafka.clients.producer.ProducerConfig;
import org.apache.kafka.clients.producer.ProducerRecord;
import org.apache.kafka.common.serialization.ByteArraySerializer;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

@Slf4j
@Component
public class KafkaFileEvents implements FileEvents, AutoCloseable {
	private final KafkaProducer<byte[], byte[]> producer;

	public KafkaFileEvents(@Value("${COCAINE_KAFKA_BROKERS:}") String brokers) {
		if (brokers.isBlank()) {
			log.info("Cocaine file events disabled: COCAINE_KAFKA_BROKERS is not set");
			producer = null;
			return;
		}
		Properties properties = new Properties();
		properties.put(ProducerConfig.BOOTSTRAP_SERVERS_CONFIG, brokers);
		properties.put(ProducerConfig.KEY_SERIALIZER_CLASS_CONFIG, ByteArraySerializer.class);
		properties.put(ProducerConfig.VALUE_SERIALIZER_CLASS_CONFIG, ByteArraySerializer.class);
		properties.put(ProducerConfig.ACKS_CONFIG, "all");
		properties.put(ProducerConfig.MAX_BLOCK_MS_CONFIG, "1000");
		properties.put(ProducerConfig.DELIVERY_TIMEOUT_MS_CONFIG, "10000");
		properties.put(ProducerConfig.REQUEST_TIMEOUT_MS_CONFIG, "5000");
		properties.put(ProducerConfig.LINGER_MS_CONFIG, "0");
		producer = new KafkaProducer<>(properties);
	}

	@Override
	public void uploaded(UUID id) {
		publish("file.uploaded", id);
	}

	@Override
	public void deleted(UUID id) {
		publish("file.deleted", id);
	}

	private void publish(String topic, UUID id) {
		if (producer == null) return;
		try {
			var record = new ProducerRecord<>(topic, "fileserver".getBytes(StandardCharsets.UTF_8),
					id.toString().getBytes(StandardCharsets.UTF_8));
			record.headers().add("dmp-event-id", UUID.randomUUID().toString().getBytes(StandardCharsets.UTF_8));
			producer.send(record, (metadata, error) -> {
				if (error != null) log.error("Failed to publish {} for file {}", topic, id, error);
			});
		} catch (RuntimeException error) {
			log.error("Failed to publish {} for file {}", topic, id, error);
		}
	}

	@Override
	public void close() {
		if (producer != null) producer.close(Duration.ofSeconds(10));
	}
}
