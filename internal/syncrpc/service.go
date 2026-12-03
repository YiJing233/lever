// Package syncrpc defines Lever's typed ConnectRPC SyncService contract over
// standard net/http + JSON using connectrpc.com/connect.
//
// Mounting the handler under `/peer/v1/rpc` makes every typed sync RPC
// automatically reachable locally (`/api/rpc/...`), over direct LAN TLS
// (`/peer/v1/rpc/...`), and through Hub's unified SMUX/QUIC tunnel proxy
// (`/api/spaces/{space}/nodes/{node}/rpc/...`).
package syncrpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"lever/internal/model"
	p "lever/internal/remoteproto"
)

const (
	ServiceName = "lever.sync.v1.SyncService"

	ProcGetOverview   = "/" + ServiceName + "/GetOverview"
	ProcGetChatPage   = "/" + ServiceName + "/GetChatPage"
	ProcGetTopicRuns  = "/" + ServiceName + "/GetTopicRuns"
	ProcSendMessage   = "/" + ServiceName + "/SendMessage"
	ProcLookupCommand = "/" + ServiceName + "/LookupCommand"
	ProcMarkRead      = "/" + ServiceName + "/MarkRead"
	ProcMarkCleared   = "/" + ServiceName + "/MarkCleared"
)

type GetOverviewRequest struct {
	IncludeProgress bool `json:"includeProgress,omitempty"`
}

type GetOverviewResponse struct {
	Overview   p.NodeOverview   `json:"overview"`
	SyncCursor model.SyncCursor `json:"syncCursor"`
	FromCache  bool             `json:"fromCache,omitempty"`
}

type GetChatPageRequest struct {
	ChatID               string `json:"chatId"`
	Before               int64  `json:"before,omitempty"`
	After                int64  `json:"after,omitempty"`
	Limit                int    `json:"limit,omitempty"`
	LazyToolOutputs      bool   `json:"lazyToolOutputs,omitempty"`
	IncludeTopicPreviews bool   `json:"includeTopicPreviews,omitempty"`
}

type GetChatPageResponse struct {
	View              model.ChatView   `json:"view"`
	SyncCursor        model.SyncCursor `json:"syncCursor"`
	WindowRunIDs      []string         `json:"windowRunIds,omitempty"`
	WindowMinSequence int64            `json:"windowMinSequence,omitempty"`
	FromCache         bool             `json:"fromCache,omitempty"`
}

type GetTopicRunsRequest struct {
	SessionID       string `json:"sessionId"`
	Before          int64  `json:"before,omitempty"`
	After           int64  `json:"after,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	LazyToolOutputs bool   `json:"lazyToolOutputs,omitempty"`
}

type GetTopicRunsResponse struct {
	Page              model.SessionRuns `json:"page"`
	SyncCursor        model.SyncCursor  `json:"syncCursor"`
	WindowRunIDs      []string          `json:"windowRunIds,omitempty"`
	WindowMinSequence int64             `json:"windowMinSequence,omitempty"`
	FromCache         bool              `json:"fromCache,omitempty"`
}

type SendMessageRequest struct {
	Input model.SendInput `json:"input"`
}

type SendMessageResponse struct {
	Receipt p.Receipt `json:"receipt"`
}

type LookupCommandRequest struct {
	CommandID string `json:"commandId"`
}

type LookupCommandResponse struct {
	Found   bool       `json:"found"`
	Receipt *p.Receipt `json:"receipt,omitempty"`
}

type MarkReadRequest struct {
	Items []model.ReadMark `json:"items"`
}

type MarkReadResponse struct {
	OK bool `json:"ok"`
}

type MarkClearedRequest struct {
	Items []model.ClearMark `json:"items"`
}

type MarkClearedResponse struct {
	OK bool `json:"ok"`
}

// Handler implements the typed SyncService business logic.
type Handler interface {
	GetOverview(context.Context, *GetOverviewRequest) (*GetOverviewResponse, error)
	GetChatPage(context.Context, *GetChatPageRequest) (*GetChatPageResponse, error)
	GetTopicRuns(context.Context, *GetTopicRunsRequest) (*GetTopicRunsResponse, error)
	SendMessage(context.Context, *SendMessageRequest) (*SendMessageResponse, error)
	LookupCommand(context.Context, *LookupCommandRequest) (*LookupCommandResponse, error)
	MarkRead(context.Context, *MarkReadRequest) (*MarkReadResponse, error)
	MarkCleared(context.Context, *MarkClearedRequest) (*MarkClearedResponse, error)
}

// jsonCodec implements connect.Codec using standard encoding/json so Go structs
// are serialized directly without requiring generated protobuf stubs.
type jsonCodec struct{}

func (jsonCodec) Name() string                  { return "json" }
func (jsonCodec) Marshal(v any) ([]byte, error) { return json.Marshal(v) }
func (jsonCodec) Unmarshal(b []byte, v any) error {
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

// ComputeWindowBounds computes the exact run IDs and minimum sequence in a page
// so clients can prune deleted/superseded runs deterministically without ever
// wiping out-of-window turns.
func ComputeWindowBounds(runs []model.Run) (ids []string, minSeq int64) {
	if len(runs) == 0 {
		return nil, 0
	}
	ids = make([]string, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
		if r.Sequence > 0 && (minSeq == 0 || r.Sequence < minSeq) {
			minSeq = r.Sequence
		}
	}
	return ids, minSeq
}

// NewHandler mounts all SyncService procedures on an http.ServeMux under prefix
// (e.g. "/peer/v1/rpc" or "/api/rpc" or "").
func NewHandler(prefix string, impl Handler, opts ...connect.HandlerOption) http.Handler {
	prefix = strings.TrimRight(prefix, "/")
	allOpts := append([]connect.HandlerOption{connect.WithCodec(jsonCodec{})}, opts...)
	mux := http.NewServeMux()

	mount := func(proc string, h http.Handler) {
		mux.Handle(prefix+proc, h)
	}

	mount(ProcGetOverview, connect.NewUnaryHandler(ProcGetOverview, func(ctx context.Context, req *connect.Request[GetOverviewRequest]) (*connect.Response[GetOverviewResponse], error) {
		res, err := impl.GetOverview(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcGetChatPage, connect.NewUnaryHandler(ProcGetChatPage, func(ctx context.Context, req *connect.Request[GetChatPageRequest]) (*connect.Response[GetChatPageResponse], error) {
		if strings.TrimSpace(req.Msg.ChatID) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("chatId required"))
		}
		res, err := impl.GetChatPage(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcGetTopicRuns, connect.NewUnaryHandler(ProcGetTopicRuns, func(ctx context.Context, req *connect.Request[GetTopicRunsRequest]) (*connect.Response[GetTopicRunsResponse], error) {
		if strings.TrimSpace(req.Msg.SessionID) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("sessionId required"))
		}
		res, err := impl.GetTopicRuns(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcSendMessage, connect.NewUnaryHandler(ProcSendMessage, func(ctx context.Context, req *connect.Request[SendMessageRequest]) (*connect.Response[SendMessageResponse], error) {
		if strings.TrimSpace(req.Msg.Input.CommandID) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("commandId required for idempotent send"))
		}
		res, err := impl.SendMessage(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcLookupCommand, connect.NewUnaryHandler(ProcLookupCommand, func(ctx context.Context, req *connect.Request[LookupCommandRequest]) (*connect.Response[LookupCommandResponse], error) {
		if strings.TrimSpace(req.Msg.CommandID) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("commandId required"))
		}
		res, err := impl.LookupCommand(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcMarkRead, connect.NewUnaryHandler(ProcMarkRead, func(ctx context.Context, req *connect.Request[MarkReadRequest]) (*connect.Response[MarkReadResponse], error) {
		res, err := impl.MarkRead(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	mount(ProcMarkCleared, connect.NewUnaryHandler(ProcMarkCleared, func(ctx context.Context, req *connect.Request[MarkClearedRequest]) (*connect.Response[MarkClearedResponse], error) {
		res, err := impl.MarkCleared(ctx, req.Msg)
		if err != nil {
			return nil, toConnectError(err)
		}
		return connect.NewResponse(res), nil
	}, allOpts...))

	return mux
}

func toConnectError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	var he *p.HTTPError
	if errors.As(err, &he) {
		switch he.Status {
		case http.StatusBadRequest:
			return connect.NewError(connect.CodeInvalidArgument, errors.New(he.Message))
		case http.StatusUnauthorized:
			return connect.NewError(connect.CodeUnauthenticated, errors.New(he.Message))
		case http.StatusForbidden:
			return connect.NewError(connect.CodePermissionDenied, errors.New(he.Message))
		case http.StatusNotFound:
			return connect.NewError(connect.CodeNotFound, errors.New(he.Message))
		case http.StatusConflict:
			return connect.NewError(connect.CodeFailedPrecondition, errors.New(he.Message))
		case http.StatusServiceUnavailable:
			return connect.NewError(connect.CodeUnavailable, errors.New(he.Message))
		}
	}
	return connect.NewError(connect.CodeInternal, err)
}

// Client is a typed ConnectRPC client for Lever's SyncService.
type Client struct {
	getOverview   *connect.Client[GetOverviewRequest, GetOverviewResponse]
	getChatPage   *connect.Client[GetChatPageRequest, GetChatPageResponse]
	getTopicRuns  *connect.Client[GetTopicRunsRequest, GetTopicRunsResponse]
	sendMessage   *connect.Client[SendMessageRequest, SendMessageResponse]
	lookupCommand *connect.Client[LookupCommandRequest, LookupCommandResponse]
	markRead      *connect.Client[MarkReadRequest, MarkReadResponse]
	markCleared   *connect.Client[MarkClearedRequest, MarkClearedResponse]
}

// NewClient constructs a ConnectRPC SyncService client pointed at baseURL
// (e.g. "http://127.0.0.1:8080/api/rpc" or "https://hub/api/spaces/s/nodes/n/rpc").
func NewClient(httpClient connect.HTTPClient, baseURL string, opts ...connect.ClientOption) *Client {
	base := strings.TrimRight(baseURL, "/")
	allOpts := append([]connect.ClientOption{connect.WithCodec(jsonCodec{})}, opts...)
	return &Client{
		getOverview:   connect.NewClient[GetOverviewRequest, GetOverviewResponse](httpClient, base+ProcGetOverview, allOpts...),
		getChatPage:   connect.NewClient[GetChatPageRequest, GetChatPageResponse](httpClient, base+ProcGetChatPage, allOpts...),
		getTopicRuns:  connect.NewClient[GetTopicRunsRequest, GetTopicRunsResponse](httpClient, base+ProcGetTopicRuns, allOpts...),
		sendMessage:   connect.NewClient[SendMessageRequest, SendMessageResponse](httpClient, base+ProcSendMessage, allOpts...),
		lookupCommand: connect.NewClient[LookupCommandRequest, LookupCommandResponse](httpClient, base+ProcLookupCommand, allOpts...),
		markRead:      connect.NewClient[MarkReadRequest, MarkReadResponse](httpClient, base+ProcMarkRead, allOpts...),
		markCleared:   connect.NewClient[MarkClearedRequest, MarkClearedResponse](httpClient, base+ProcMarkCleared, allOpts...),
	}
}

func (c *Client) GetOverview(ctx context.Context, req *GetOverviewRequest) (*GetOverviewResponse, error) {
	res, err := c.getOverview.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) GetChatPage(ctx context.Context, req *GetChatPageRequest) (*GetChatPageResponse, error) {
	res, err := c.getChatPage.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) GetTopicRuns(ctx context.Context, req *GetTopicRunsRequest) (*GetTopicRunsResponse, error) {
	res, err := c.getTopicRuns.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) SendMessage(ctx context.Context, req *SendMessageRequest) (*SendMessageResponse, error) {
	res, err := c.sendMessage.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) LookupCommand(ctx context.Context, req *LookupCommandRequest) (*LookupCommandResponse, error) {
	res, err := c.lookupCommand.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) MarkRead(ctx context.Context, req *MarkReadRequest) (*MarkReadResponse, error) {
	res, err := c.markRead.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c *Client) MarkCleared(ctx context.Context, req *MarkClearedRequest) (*MarkClearedResponse, error) {
	res, err := c.markCleared.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}
