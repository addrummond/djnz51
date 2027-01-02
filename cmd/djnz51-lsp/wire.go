package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type object = map[string]any
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type initializeParams struct {
	RootURI          string                 `json:"rootUri"`
	WorkspaceFolders []struct{ URI string } `json:"workspaceFolders"`
	Capabilities     struct {
		Workspace struct {
			DidChangeWatchedFiles struct{ DynamicRegistration bool }
		}
	}
}

// LSP request IDs are strings or signed 32-bit integers. A missing ID
// denotes a notification. A JSON null ID is invalid for LSP requests.
func validID(id json.RawMessage) bool {
	if len(id) == 0 || id[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 32)
	return err == nil
}

// Cancellation and duplicate detection compare ID values. The original
// JSON spelling is retained for replies, including escaped string IDs.
func requestKey(id json.RawMessage) string {
	if len(id) > 0 && id[0] == '"' {
		var name string
		_ = json.Unmarshal(id, &name)
		return "s" + name
	}
	if string(id) == "-0" {
		return "0"
	}
	return string(id)
}

func frame(r *bufio.Reader) ([]byte, error) {
	size := -1
	for count := 0; count < 32; count++ {
		line, err := r.ReadSlice('\n')
		if err != nil {
			if err == io.EOF && (count > 0 || len(line) > 0) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if string(line) == "\r\n" && size >= 0 {
			body := make([]byte, size)
			_, err = io.ReadFull(r, body)
			return body, err
		}
		key, value, ok := strings.Cut(string(line), ":")
		if !ok {
			return nil, errors.New("invalid LSP header")
		}
		if strings.EqualFold(key, "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 || n > 32<<20 || size != -1 {
				return nil, errors.New("invalid Content-Length")
			}
			size = n
		}
	}
	return nil, errors.New("too many headers")
}

func write(w io.Writer, m object) error {
	m["jsonrpc"] = "2.0"
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return err
}
func failure(id json.RawMessage, code int, reason string) object {
	return object{"id": id, "error": object{"code": code, "message": reason}}
}
func success(id json.RawMessage, result any) object { return object{"id": id, "result": result} }
