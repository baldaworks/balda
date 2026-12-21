// Package mcptool registers Balda tools with the MCP SDK.
package mcptool

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Add preserves the typed error payload alongside the human-readable message.
func Add[In, Out any](server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		result, out, err := handler(ctx, req, in)
		// The SDK only populates StructuredContent automatically on success.
		if err == nil && result != nil && result.IsError && result.StructuredContent == nil {
			result.StructuredContent = out
		}
		return result, out, err
	})
}
