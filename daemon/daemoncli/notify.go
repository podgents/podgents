package daemoncli

import (
	"net"
	"os"
	"runtime"
)

// notifyReady sends READY=1 to systemd.
//
// Only a managed unit (Type=notify) sets NOTIFY_SOCKET; do nothing otherwise.
// Ready means "single-instance lock acquired + registered + heartbeat acknowledged
// by the controller", not "the process started": a new version must stay pending
// until it is actually usable, so a failure can be rolled back.
func notifyReady() {
	if runtime.GOOS != "linux" {
		return
	}
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return
	}
	address := &net.UnixAddr{Name: socket, Net: "unixgram"}
	connection, err := net.DialUnix("unixgram", nil, address)
	if err != nil {
		return
	}
	defer func() { _ = connection.Close() }()
	_, _ = connection.Write([]byte("READY=1"))
}

// notifyStopping tells systemd about a graceful exit so the stop is not treated as a failure.
func notifyStopping() {
	if runtime.GOOS != "linux" {
		return
	}
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return
	}
	connection, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return
	}
	defer func() { _ = connection.Close() }()
	_, _ = connection.Write([]byte("STOPPING=1"))
}
