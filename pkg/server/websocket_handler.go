package server

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	ashttp "github.com/ayushanand18/crazyhttp/internal/http"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
	gws "github.com/gorilla/websocket"
)

func websocketHandler(
	ctx context.Context,
	conn *gws.Conn,
	w http.ResponseWriter,
	r *http.Request,
	ws *websocket,
	handler types.WebsocketHandlerFunc,
) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	requestChannel := make(chan types.WebsocketStreamChunk)
	responseChannel := make(chan types.WebsocketStreamChunk)

	// helper to close all channels once
	var once sync.Once
	closeAll := func() {
		once.Do(func() {
			close(requestChannel)
			close(responseChannel)
		})
	}

	// attach to context
	ctx = context.WithValue(ctx, constants.WebsocketRequestChannel, requestChannel)
	ctx = context.WithValue(ctx, constants.WebsocketResponseChannel, responseChannel)

	// Reader goroutine
	go func() {
		defer func() {
			cancel()
			closeAll()
		}()

		for {
			mt, message, err := conn.ReadMessage()
			if err != nil {
				if gws.IsCloseError(err,
					gws.CloseGoingAway,
					gws.CloseNormalClosure) {
					slog.Info("WebSocket connection closed by client")
				} else {
					slog.Error("Error receiving WebSocket message", "error", err)
				}
				return
			}

			if ws.rateLimiter != nil {
				k, ok := rateLimitKey(ctx, r, ws.rateLimitContextKey)
				if !ok {
					w.WriteHeader(http.StatusInternalServerError)
					slog.ErrorContext(ctx, "rate limit key is not a string")
					return
				}
				if !ws.rateLimiter.Allow(k) {
					// Over the limit: drop the message, keep the socket.
					continue
				}
			}

			msg, err := ashttp.GetDefaultSerialization(message)
			if err != nil {
				w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(err))
				return
			}

			if ws.beforeServeMiddleware != nil {
				_, out, err := ws.beforeServeMiddleware(ctx, msg)
				if err != nil {
					slog.ErrorContext(ctx, "websocket message rejected by middleware", "error", err)
					// WriteControl is the one write that is safe alongside the writer loop.
					_ = conn.WriteControl(gws.CloseMessage,
						gws.FormatCloseMessage(gws.ClosePolicyViolation, "message rejected"),
						time.Now().Add(time.Second))
					return
				}
				if replaced, ok := out.([]byte); ok {
					msg = replaced
				}
			}

			select {
			case requestChannel <- types.WebsocketStreamChunk{
				MessageType: types.WebsocketMessageType(mt),
				Data:        msg,
			}:
			case <-ctx.Done():
				return
			}
		}
	}()

	// Handler goroutine
	go func() {
		defer cancel()
		handler(ctx)
	}()

	// Writer loop (main goroutine)
	for {
		select {
		case chunk, ok := <-responseChannel:
			if !ok {
				return
			}

			if chunk.MessageType == types.WebsocketUnspecifiedMessage {
				chunk.MessageType = types.WebsocketTextMessage
			}

			var headers map[string][]string
			var encoded []byte
			var err error

			var data interface{} = chunk.Data
			if ws.afterServeMiddleware != nil {
				data, err = ws.afterServeMiddleware(ctx, data)
				if err != nil {
					slog.ErrorContext(ctx, "websocket message dropped by middleware", "error", err)
					continue
				}
			}

			if ws.encoder != nil {
				headers, encoded, err = ws.encoder(ctx, data, nil)
			} else {
				headers, encoded, err = ashttp.DefaultHttpEncode(ctx, data)
			}
			if err != nil {
				w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(err))
				return
			}

			for key, value := range headers {
				w.Header().Del(key)
				for _, v := range value {
					w.Header().Add(key, v)
				}
			}

			if err := conn.WriteMessage(chunk.MessageType.ToInt(), encoded); err != nil {
				slog.Error("Error sending WebSocket message", "error", err)
				return
			}

		case <-ctx.Done():
			// someone canceled (reader, handler, or connection closed)
			closeAll()
			return
		}
	}
}
