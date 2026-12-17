module github.com/JackLanger/DMP/ServiceDirectory

go 1.26.10

require cocaine v0.0.0-00010101000000-000000000000

require github.com/joho/godotenv v1.5.1 // indirect

require (
	github.com/klauspost/compress v1.15.9 // indirect
	github.com/pierrec/lz4/v4 v4.1.15 // indirect
	github.com/segmentio/kafka-go v0.4.51 // indirect
	go-core v0.0.0-00010101000000-000000000000
	google.golang.org/protobuf v1.36.10 // indirect
)

replace cocaine => ../cocaine

replace go-core => ../gocore
