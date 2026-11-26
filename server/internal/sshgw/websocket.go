package sshgw

import (
	"io"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// webSocketStream adapts a WebSocket binary message stream to net.Conn so the unchanged SSH
// transport can run inside the platform's existing HTTPS endpoint. Each Write is one binary
// message and each message is replayed as a byte stream on Read.
type webSocketStream struct {
	conn    *websocket.Conn
	reader  io.Reader
	readMu  sync.Mutex
	writeMu sync.Mutex
}

func newWebSocketStream(conn *websocket.Conn) *webSocketStream {
	return &webSocketStream{conn: conn}
}

// Read returns bytes from the current binary message, moving to the next message at its end.
func (c *webSocketStream) Read(payload []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	for {
		if c.reader == nil {
			messageType, reader, err := c.conn.NextReader()
			if err != nil {
				return 0, err
			}
			if messageType != websocket.BinaryMessage {
				// Only terminal bytes are meaningful; text and control frames are handled by the
				// WebSocket library and never enter the SSH stream.
				continue
			}
			c.reader = reader
		}
		count, err := c.reader.Read(payload)
		if err == io.EOF {
			c.reader = nil
			if count > 0 {
				return count, nil
			}
			continue
		}
		return count, err
	}
}

// Write sends one binary message. A Write is never split; SSH writes are already framed packets.
func (c *webSocketStream) Write(payload []byte) (int, error) {
	if len(payload) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	writer, err := c.conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return 0, err
	}
	count, writeErr := writer.Write(payload)
	closeErr := writer.Close()
	if writeErr != nil {
		return count, writeErr
	}
	return count, closeErr
}

func (c *webSocketStream) Close() error { return c.conn.Close() }

func (c *webSocketStream) LocalAddr() net.Addr  { return c.conn.LocalAddr() }
func (c *webSocketStream) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

func (c *webSocketStream) SetDeadline(deadline time.Time) error {
	if err := c.conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	return c.conn.SetWriteDeadline(deadline)
}

func (c *webSocketStream) SetReadDeadline(deadline time.Time) error {
	return c.conn.SetReadDeadline(deadline)
}

func (c *webSocketStream) SetWriteDeadline(deadline time.Time) error {
	return c.conn.SetWriteDeadline(deadline)
}
