package mcpserver

import "encoding/json"

var listResourcesInputSchema = json.RawMessage(`{"type":"object","additionalProperties":false}`)

var listResourcesOutputSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "resources": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "pattern": "^[a-z][a-z0-9-]{0,62}$"},
          "kind": {"type": "string"},
          "description": {"type": "string"},
          "capabilities": {"type": "array", "items": {"type": "string"}}
        },
        "required": ["name", "kind", "description", "capabilities"],
        "additionalProperties": false
      }
    }
  },
  "required": ["resources"],
  "additionalProperties": false
}`)

var depEntrySchema = `{
  "type": "object",
  "properties": {
    "name": {"type": "string"},
    "kind": {"type": "string"},
    "state": {"type": "string"},
    "access_token_expires_at": {"type": "string"},
    "role_credentials_expires_at": {"type": "string"},
    "client_registration_expires_at": {"type": "string"},
    "last_error": {"type": "string"},
    "login_command": {"type": "string"}
  },
  "required": ["name", "kind", "state", "access_token_expires_at", "role_credentials_expires_at", "client_registration_expires_at", "last_error", "login_command"],
  "additionalProperties": false
}`

var dependencyStatusInputSchema = json.RawMessage(`{"type":"object","additionalProperties":false}`)

var dependencyStatusOutputSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "dependencies": {
      "type": "array",
      "items": ` + depEntrySchema + `
    }
  },
  "required": ["dependencies"],
  "additionalProperties": false
}`)

var dependencyRefreshInputSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "name": {"type": "string", "minLength": 1}
  },
  "required": ["name"],
  "additionalProperties": false
}`)

var dependencyRefreshOutputSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "dependency": ` + depEntrySchema + `
  },
  "required": ["dependency"],
  "additionalProperties": false
}`)
