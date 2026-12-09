// Package api embeds the OpenAPI contract, the source of truth for the HTTP API.
package api

import _ "embed"

//go:embed openapi.yaml
var OpenAPI []byte
