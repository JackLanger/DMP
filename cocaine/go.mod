module cocaine

go 1.26.10

require (
	github.com/joho/godotenv v1.5.1
	github.com/segmentio/kafka-go v0.4.51
	google.golang.org/protobuf v1.36.10
)

require (
	github.com/klauspost/compress v1.15.9 // indirect
	github.com/pierrec/lz4/v4 v4.1.15 // indirect
	github.com/stretchr/testify v1.9.0 // indirect
)

replace go-core => ../gocore
