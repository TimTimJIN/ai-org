package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
)

const rpcLimit = 128 << 10

var ErrFrame = errors.New("invalid RPC frame")

// ServeOffline owns one already verified, local, duplex stream. Close must
// interrupt both Read and Write. No listener, path or identity comes from the wire.
// Each connection starts with its own initialize handshake.
func (q ResearchQueue) ServeOffline(ctx context.Context, p Principal, stream io.ReadWriteCloser) error {
	closeStream := sync.OnceFunc(func() { _ = stream.Close() })
	defer closeStream()
	stop := context.AfterFunc(ctx, closeStream)
	defer stop()
	s := q.OfflineSession(p)
	reader := bufio.NewReaderSize(stream, rpcLimit+2)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return streamEnd(ctx, line, err)
		}
		raw := bytes.TrimSuffix(line[:len(line)-1], []byte{'\r'})
		if len(raw) > rpcLimit {
			return ErrFrame
		}
		if reply := s.Handle(ctx, raw); reply != nil {
			if err := writeReply(ctx, stream, reply); err != nil {
				return err
			}
		}
	}
}

func streamEnd(ctx context.Context, line []byte, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == io.EOF && len(line) == 0 {
		return nil
	}
	if err == io.EOF || err == bufio.ErrBufferFull {
		return ErrFrame
	}
	return err
}
func writeReply(ctx context.Context, w io.Writer, reply []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := w.Write(append(reply, '\n'))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && n != len(reply)+1 {
		return io.ErrShortWrite
	}
	return err
}
