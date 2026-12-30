package appserver

import (
	"context"
	"encoding/json"
	"io"
	"sync"
)

type pendingTurn struct {
	id, thread string
	cancel     context.CancelFunc
}

type clientFrame struct {
	line []byte
	ctx  context.Context
	turn *pendingTurn
}

// The reader can interrupt a pending decision while the single protocol
// writer preserves message order. The queue bounds read-ahead and memory.
func (a *adapter) relayClient(ctx context.Context, input io.Reader, child, client io.Writer) error {
	if !a.hosted.Enabled() {
		return relayLines(input, func(line []byte) error { return a.clientLine(ctx, line, child, client) })
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	queue := make(chan clientFrame, 4)
	done := make(chan error, 1)
	var mu sync.Mutex
	pending := map[*pendingTurn]bool{}
	go func() {
		defer close(queue)
		done <- relayLines(input, func(line []byte) error {
			frame := clientFrame{line: line, ctx: ctx}
			var msg struct {
				envelope
				Params struct {
					ThreadID string
					ID       json.RawMessage
				}
			}
			if json.Unmarshal(line, &msg) == nil {
				mu.Lock()
				switch msg.Method {
				case "turn/start":
					if validID(msg.ID) {
						turn := &pendingTurn{id: string(msg.ID), thread: msg.Params.ThreadID}
						frame.ctx, turn.cancel = context.WithCancel(ctx)
						frame.turn = turn
						pending[turn] = true
					}
				case "$/cancelRequest", "turn/interrupt":
					for turn := range pending {
						if msg.Method == "$/cancelRequest" && turn.id == string(msg.Params.ID) ||
							msg.Method == "turn/interrupt" && turn.thread != "" && turn.thread == msg.Params.ThreadID {
							turn.cancel()
						}
					}
				}
				mu.Unlock()
			}
			select {
			case queue <- frame:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	for frame := range queue {
		err := a.clientLine(frame.ctx, frame.line, child, client)
		if frame.turn != nil {
			mu.Lock()
			delete(pending, frame.turn)
			frame.turn.cancel()
			mu.Unlock()
		}
		if err != nil {
			return err
		}
	}
	return <-done
}
