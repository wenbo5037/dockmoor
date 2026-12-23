package rpc

import (
	"bufio"
	"errors"
	"net"
	"strings"
	"testing"
)

func TestClientCallDecodesRPCError(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		reader := bufio.NewReader(serverConn)
		_, _ = reader.ReadString('\n')
		_, _ = serverConn.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}` + "\n"))
	}()

	client := NewClient(clientConn)
	var out any
	err := client.Call("x", nil, &out)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("Call error = %v, want *RPCError", err)
	}
	if rpcErr.Code != CodeMethodNotFound {
		t.Fatalf("error code = %d, want %d", rpcErr.Code, CodeMethodNotFound)
	}
}

func TestClientCallRejectsOversizedResponse(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		_, _ = bufio.NewReader(serverConn).ReadString('\n')
		_, _ = serverConn.Write([]byte(strings.Repeat("a", MaxControlMessageBytes+16) + "\n"))
	}()

	client := NewClient(clientConn)
	err := client.Call("ping", nil, nil)
	if err == nil {
		t.Fatal("Call succeeded on oversized response, want error")
	}
}
