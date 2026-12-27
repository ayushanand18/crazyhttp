package constants

const (
	DEFAULT_SERVER_IP_ADDRESS = ""
	DEFAULT_SERVER_PORT       = 443
)

const (
	DEFAULT_H1_SERVER_IP_ADDRESS = ""
	DEFAULT_H1_SERVER_PORT       = 443
)

// The MCP and admin listeners expose more than the public API does, so they
// bind to the loopback interface unless configured otherwise.
const (
	DEFAULT_MCP_SERVER_IP_ADDRESS = "127.0.0.1"
	DEFAULT_MCP_SERVER_PORT       = 4432
)

const (
	DEFAULT_ADMIN_SERVER_IP_ADDRESS = "127.0.0.1"
	DEFAULT_ADMIN_SERVER_PORT       = 9090
)
