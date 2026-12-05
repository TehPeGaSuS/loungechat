package core

import (
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestDisconnectText(t *testing.T) {
	addr := &net.TCPAddr{IP: net.ParseIP("2a01:4f8:c014:ab1c::1"), Port: 6697}
	op := func(e error) error { return &net.OpError{Op: "read", Net: "tcp", Addr: addr, Err: e} }
	for in, want := range map[error]string{
		op(net.ErrClosed):          "Disconnected (closed by LoungeChat) from [2a01:4f8:c014:ab1c::1]:6697",
		io.EOF:                     "Disconnected: the server closed the connection",
		op(os.ErrDeadlineExceeded): "Disconnected from [2a01:4f8:c014:ab1c::1]:6697: no reply from the server (timed out)",
		op(&os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}): "Disconnected from [2a01:4f8:c014:ab1c::1]:6697: connection reset by the server",
		fmt.Errorf("weird"): "Disconnected: weird",
	} {
		if got := disconnectText(in); got != want {
			t.Errorf("%v:\n got %q\nwant %q", in, got, want)
		}
	}
}
