package main

const openapiSpec = `{
  "openapi": "3.0.3",
  "info": {
    "title": "claude-serve API",
    "description": "HTTP server wrapping Claude Code CLI with Ollama and OpenAI compatible APIs.",
    "version": "1.0.0",
    "license": {"name": "GPL-3.0", "url": "https://www.gnu.org/licenses/gpl-3.0.html"}
  },
  "servers": [{"url": "http://127.0.0.1:11435"}],
  "paths": {
    "/health": {
      "get": {
        "tags": ["Health"],
        "summary": "Health check",
        "responses": {
          "200": {
            "description": "Server is healthy",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/HealthResponse"}}}
          }
        }
      }
    },
    "/api/tags": {
      "get": {
        "tags": ["Ollama"],
        "summary": "List available models",
        "security": [{"bearerAuth": []}],
        "responses": {
          "200": {
            "description": "List of models",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/TagsResponse"}}}
          }
        }
      }
    },
    "/api/version": {
      "get": {
        "tags": ["Ollama"],
        "summary": "Get server version",
        "security": [{"bearerAuth": []}],
        "responses": {
          "200": {
            "description": "Version info",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/VersionResponse"}}}
          }
        }
      }
    },
    "/api/chat": {
      "post": {
        "tags": ["Ollama"],
        "summary": "Chat completion",
        "description": "Generate a chat response. Streams by default.",
        "security": [{"bearerAuth": []}],
        "requestBody": {
          "required": true,
          "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ChatRequest"}}}
        },
        "responses": {
          "200": {
            "description": "Chat response (streamed NDJSON or single JSON)",
            "content": {
              "application/x-ndjson": {"schema": {"$ref": "#/components/schemas/ChatResponse"}},
              "application/json": {"schema": {"$ref": "#/components/schemas/ChatResponse"}}
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"}
        }
      }
    },
    "/api/generate": {
      "post": {
        "tags": ["Ollama"],
        "summary": "Text generation",
        "description": "Generate text from a prompt. Streams by default.",
        "security": [{"bearerAuth": []}],
        "requestBody": {
          "required": true,
          "content": {"application/json": {"schema": {"$ref": "#/components/schemas/GenerateRequest"}}}
        },
        "responses": {
          "200": {
            "description": "Generate response",
            "content": {
              "application/x-ndjson": {"schema": {"$ref": "#/components/schemas/GenerateResponse"}},
              "application/json": {"schema": {"$ref": "#/components/schemas/GenerateResponse"}}
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"}
        }
      }
    },
    "/v1/models": {
      "get": {
        "tags": ["OpenAI"],
        "summary": "List models",
        "security": [{"bearerAuth": []}],
        "responses": {
          "200": {
            "description": "List of models",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/V1ModelsResponse"}}}
          }
        }
      }
    },
    "/v1/chat/completions": {
      "post": {
        "tags": ["OpenAI"],
        "summary": "Chat completions",
        "description": "OpenAI-compatible chat completions. Streams SSE by default.",
        "security": [{"bearerAuth": []}],
        "requestBody": {
          "required": true,
          "content": {"application/json": {"schema": {"$ref": "#/components/schemas/V1ChatRequest"}}}
        },
        "responses": {
          "200": {
            "description": "Chat completion response",
            "content": {
              "text/event-stream": {"schema": {"$ref": "#/components/schemas/V1ChatResponse"}},
              "application/json": {"schema": {"$ref": "#/components/schemas/V1ChatResponse"}}
            }
          },
          "400": {"$ref": "#/components/responses/V1BadRequest"}
        }
      }
    },
    "/v1/sessions": {
      "get": {
        "tags": ["Claude Code"],
        "summary": "List sessions",
        "description": "List Claude Code sessions for the configured working directory.",
        "security": [{"bearerAuth": []}],
        "responses": {
          "200": {
            "description": "List of sessions",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/SessionsResponse"}}}
          }
        }
      }
    },
    "/v1/active": {
      "get": {
        "tags": ["Claude Code"],
        "summary": "List active sessions",
        "description": "List currently active WebSocket sessions.",
        "security": [{"bearerAuth": []}],
        "responses": {
          "200": {
            "description": "List of active session IDs",
            "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ActiveSessionsResponse"}}}
          }
        }
      }
    },
    "/v1/claude-stream": {
      "get": {
        "tags": ["Claude Code"],
        "summary": "Claude streaming (WebSocket)",
        "description": "WebSocket endpoint for Claude Code streaming. Send JSON messages, receive stream-json output. Use ?resume=<id> to resume a session.",
        "security": [{"bearerAuth": []}],
        "parameters": [
          {
            "name": "resume",
            "in": "query",
            "description": "Session ID to resume",
            "schema": {"type": "string"}
          }
        ],
        "responses": {
          "101": {"description": "Switching to WebSocket protocol"}
        }
      }
    },
    "/v1/shell": {
      "get": {
        "tags": ["Claude Code"],
        "summary": "PTY shell (WebSocket)",
        "description": "WebSocket endpoint for PTY shell access (xterm.js compatible). Send {\"cols\":80,\"rows\":24} to resize.",
        "security": [{"bearerAuth": []}],
        "responses": {
          "101": {"description": "Switching to WebSocket protocol"}
        }
      }
    }
  },
  "components": {
    "securitySchemes": {
      "bearerAuth": {
        "type": "http",
        "scheme": "bearer",
        "bearerFormat": "JWT",
        "description": "JWT token. Generate with: ./tmp/jwt token <secret>"
      }
    },
    "responses": {
      "BadRequest": {
        "description": "Invalid request",
        "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ErrorResponse"}}}
      },
      "V1BadRequest": {
        "description": "Invalid request",
        "content": {"application/json": {"schema": {"$ref": "#/components/schemas/V1ErrorResponse"}}}
      }
    },
    "schemas": {
      "HealthResponse": {
        "type": "object",
        "properties": {"status": {"type": "string", "example": "ok"}}
      },
      "VersionResponse": {
        "type": "object",
        "properties": {"version": {"type": "string", "example": "claude-serve 0.2.0"}}
      },
      "TagsResponse": {
        "type": "object",
        "properties": {
          "models": {
            "type": "array",
            "items": {"$ref": "#/components/schemas/ModelInfo"}
          }
        }
      },
      "ModelInfo": {
        "type": "object",
        "properties": {
          "name": {"type": "string", "example": "claude-code"},
          "modified_at": {"type": "string", "format": "date-time"},
          "size": {"type": "integer", "example": 0}
        }
      },
      "Message": {
        "type": "object",
        "required": ["role", "content"],
        "properties": {
          "role": {"type": "string", "enum": ["system", "user", "assistant"], "example": "user"},
          "content": {"type": "string", "example": "Hello, how are you?"}
        }
      },
      "ToolOptions": {
        "type": "object",
        "description": "Optional tool configuration for Claude Code",
        "properties": {
          "tools": {
            "type": "string",
            "description": "Tool access level",
            "enum": ["all", "computer", "mcp", "none"],
            "example": "all"
          },
          "allowed_tools": {
            "type": "string",
            "description": "Comma-separated list of allowed tools",
            "example": "Read,Write,Bash"
          },
          "disallowed_tools": {
            "type": "string",
            "description": "Comma-separated list of disallowed tools",
            "example": "WebFetch"
          },
          "permission_mode": {
            "type": "string",
            "description": "Permission handling mode",
            "enum": ["auto", "bypassPermissions"],
            "example": "auto"
          },
          "raw_output": {
            "type": "boolean",
            "description": "Return raw stream-json with full tool calls/results (NDJSON)",
            "default": false
          },
          "system_prompt": {
            "type": "string",
            "description": "Custom system prompt to use for the session"
          }
        }
      },
      "ChatRequest": {
        "allOf": [
          {"$ref": "#/components/schemas/ToolOptions"},
          {
            "type": "object",
            "required": ["messages"],
            "properties": {
              "model": {"type": "string", "example": "claude-code"},
              "messages": {
                "type": "array",
                "items": {"$ref": "#/components/schemas/Message"},
                "minItems": 1
              },
              "stream": {"type": "boolean", "default": true}
            }
          }
        ]
      },
      "ChatResponse": {
        "type": "object",
        "properties": {
          "model": {"type": "string"},
          "created_at": {"type": "string", "format": "date-time"},
          "message": {"$ref": "#/components/schemas/Message"},
          "done": {"type": "boolean"}
        }
      },
      "GenerateRequest": {
        "allOf": [
          {"$ref": "#/components/schemas/ToolOptions"},
          {
            "type": "object",
            "required": ["prompt"],
            "properties": {
              "model": {"type": "string", "example": "claude-code"},
              "prompt": {"type": "string", "example": "Write a haiku about coding"},
              "stream": {"type": "boolean", "default": true}
            }
          }
        ]
      },
      "GenerateResponse": {
        "type": "object",
        "properties": {
          "model": {"type": "string"},
          "created_at": {"type": "string", "format": "date-time"},
          "response": {"type": "string"},
          "done": {"type": "boolean"}
        }
      },
      "V1ChatRequest": {
        "allOf": [
          {"$ref": "#/components/schemas/ToolOptions"},
          {
            "type": "object",
            "required": ["messages"],
            "properties": {
              "model": {"type": "string", "example": "claude-code"},
              "messages": {
                "type": "array",
                "items": {"$ref": "#/components/schemas/Message"},
                "minItems": 1
              },
              "stream": {"type": "boolean", "default": true}
            }
          }
        ]
      },
      "V1ChatResponse": {
        "type": "object",
        "properties": {
          "id": {"type": "string", "example": "chatcmpl-20240101120000"},
          "object": {"type": "string", "enum": ["chat.completion", "chat.completion.chunk"]},
          "created": {"type": "integer"},
          "model": {"type": "string"},
          "choices": {
            "type": "array",
            "items": {
              "type": "object",
              "properties": {
                "index": {"type": "integer"},
                "message": {"$ref": "#/components/schemas/Message"},
                "delta": {
                  "type": "object",
                  "properties": {
                    "role": {"type": "string"},
                    "content": {"type": "string"}
                  }
                },
                "finish_reason": {"type": "string", "nullable": true}
              }
            }
          },
          "usage": {
            "type": "object",
            "properties": {
              "prompt_tokens": {"type": "integer"},
              "completion_tokens": {"type": "integer"},
              "total_tokens": {"type": "integer"}
            }
          }
        }
      },
      "V1ModelsResponse": {
        "type": "object",
        "properties": {
          "object": {"type": "string", "example": "list"},
          "data": {
            "type": "array",
            "items": {
              "type": "object",
              "properties": {
                "id": {"type": "string", "example": "claude-code"},
                "object": {"type": "string", "example": "model"},
                "created": {"type": "integer"},
                "owned_by": {"type": "string", "example": "anthropic"}
              }
            }
          }
        }
      },
      "SessionsResponse": {
        "type": "object",
        "properties": {
          "sessions": {
            "type": "array",
            "items": {
              "type": "object",
              "properties": {
                "id": {"type": "string"},
                "modified_at": {"type": "string", "format": "date-time"},
                "size": {"type": "integer"}
              }
            }
          }
        }
      },
      "ActiveSessionsResponse": {
        "type": "object",
        "properties": {
          "active": {
            "type": "array",
            "items": {"type": "string"},
            "description": "List of active session IDs"
          }
        }
      },
      "ErrorResponse": {
        "type": "object",
        "properties": {"error": {"type": "string"}}
      },
      "V1ErrorResponse": {
        "type": "object",
        "properties": {
          "error": {
            "type": "object",
            "properties": {
              "message": {"type": "string"},
              "type": {"type": "string"},
              "code": {"type": "string"}
            }
          }
        }
      }
    }
  }
}`
