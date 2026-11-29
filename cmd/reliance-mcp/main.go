// Command reliance-mcp is the adapter that a coding assistant starts. It
// speaks MCP over standard input and output, offers the tools propose, read
// and submit, and forwards each tool call to the service as one request
// over its socket.
package main

import "os"

// trustPath is the only place the adapter learns where the service is and
// which account runs it. No option or environment variable changes it.
const trustPath = "/etc/reliance/trust.json"

func main() {
	os.Exit(run(trustPath, os.Stdin, os.Stdout, os.Stderr))
}
