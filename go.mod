module github.com/fredrir/dot-agents

go 1.27.3

tool (
	connectrpc.com/connect/cmd/protoc-gen-connect-go
	google.golang.org/protobuf/cmd/protoc-gen-go
)

require (
	connectrpc.com/connect v1.21.1
	github.com/google/jsonschema-go v0.4.4
	google.golang.org/protobuf v1.36.12
)
