package ssmfake

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	hdrBodyLen  = 116
	hdrTotalLen = 120

	msgTypeHandshakeReq      = "handshake_request"
	msgTypeHandshakeResp     = "handshake_response"
	msgTypeHandshakeComplete = "handshake_complete"
	msgTypeInputStreamData   = "input_stream_data"
	msgTypeOutputStreamData  = "output_stream_data"
	msgTypeAcknowledge       = "acknowledge"
	msgTypePausePublication  = "pause_publication"
	msgTypeStartPublication  = "start_publication"

	payloadTypeOutput            uint32 = 1
	payloadTypeHandshakeRequest  uint32 = 5
	payloadTypeHandshakeResponse uint32 = 6
	payloadTypeHandshakeComplete uint32 = 7
	payloadTypeFlag              uint32 = 10

	FlagDisconnectToPort   = uint32(1)
	FlagTerminateSession   = uint32(2)
	FlagConnectToPortError = uint32(3)
)

type Message struct {
	MessageType    string
	SequenceNumber int64
	Flags          uint64
	MessageID      [16]byte
	PayloadType    uint32
	Payload        []byte
}

type OpenDataChannelInput struct {
	TokenValue    string `json:"TokenValue"`
	ClientId      string `json:"ClientId"`
	ClientVersion string `json:"ClientVersion"`
}

type RequestedClientAction struct {
	ActionType string `json:"ActionType"`
}

type HandshakeRequestPayload struct {
	AgentVersion           string                  `json:"AgentVersion"`
	RequestedClientActions []RequestedClientAction `json:"RequestedClientActions"`
}

type HandshakeResponse struct {
	ClientVersion          string `json:"ClientVersion"`
	ProcessedClientActions []struct {
		ActionType   string `json:"ActionType"`
		ActionStatus int    `json:"ActionStatus"`
	} `json:"ProcessedClientActions"`
}

type AcknowledgeContent struct {
	AcknowledgedMessageType           string `json:"AcknowledgedMessageType"`
	AcknowledgedMessageId             string `json:"AcknowledgedMessageId"`
	AcknowledgedMessageSequenceNumber int64  `json:"AcknowledgedMessageSequenceNumber"`
}

type AgentConfig struct {
	AgentVersion    string
	HandshakeAction string
	OnData          func(payload []byte) []byte
	SkipDataAck     bool
}

type Agent struct {
	cfg AgentConfig

	mu             sync.Mutex
	openInput      *OpenDataChannelInput
	handshakeResp  *HandshakeResponse
	received       []Message
	ackReceived    chan struct{}
	firstMsgIsText bool
	conn           *websocket.Conn
	seqOut         int64
	inExpected     int64
	muxSelected    bool
	stalled        bool
}

func NewAgent(cfg AgentConfig) *Agent {
	if cfg.AgentVersion == "" {
		cfg.AgentVersion = "3.2.0.0"
	}
	if cfg.HandshakeAction == "" {
		cfg.HandshakeAction = "SessionType"
	}
	return &Agent{
		cfg:         cfg,
		ackReceived: make(chan struct{}, 1),
		seqOut:      FirstDataSequenceNumber,
	}
}

func (a *Agent) Start() *httptest.Server {
	return httptest.NewServer(a)
}

func (a *Agent) StartOn(ln net.Listener) *httptest.Server {
	srv := httptest.NewUnstartedServer(a)
	srv.Listener = ln
	srv.Start()
	return srv
}

func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(32 * 1024 * 1024)
	ctx := context.Background()

	msgType, data, err := conn.Read(ctx)
	if err != nil {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	a.mu.Lock()
	a.firstMsgIsText = (msgType == websocket.MessageText)
	a.mu.Unlock()

	if msgType != websocket.MessageText {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}

	var openInput OpenDataChannelInput
	if err := json.Unmarshal(data, &openInput); err != nil {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	a.mu.Lock()
	a.openInput = &openInput
	a.mu.Unlock()

	if openInput.TokenValue == "" || openInput.ClientId == "" || openInput.ClientVersion == "" {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}

	for range 2 {
		if err := a.sendHandshakeRequest(ctx, conn); err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
	}

	gotAck := false
	for !gotAck {
		_, data, err = conn.Read(ctx)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		msg, err := decodeMsg(data)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		if msg.MessageType == msgTypeAcknowledge {
			gotAck = true
		} else if msg.MessageType == msgTypeInputStreamData && msg.PayloadType == payloadTypeHandshakeResponse {
			if err := a.sendHandshakeRequest(ctx, conn); err != nil {
				conn.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}

	gotResp := false
	for !gotResp {
		_, data, err = conn.Read(ctx)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		msg, err := decodeMsg(data)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		if msg.MessageType == msgTypeInputStreamData && msg.PayloadType == payloadTypeHandshakeResponse {
			var hResp HandshakeResponse
			if err := json.Unmarshal(msg.Payload, &hResp); err != nil {
				conn.Close(websocket.StatusNormalClosure, "")
				return
			}
			a.mu.Lock()
			a.handshakeResp = &hResp
			if msg.SequenceNumber == a.inExpected {
				a.inExpected++
			}
			a.muxSelected = SelectsMuxPortForwarding(hResp.ClientVersion)
			a.mu.Unlock()
			gotResp = true
		}
	}

	if err := a.sendHandshakeComplete(ctx, conn); err != nil {
		conn.Close(websocket.StatusNormalClosure, "")
		return
	}

	for {
		_, data, err = conn.Read(ctx)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		msg, err := decodeMsg(data)
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "")
			return
		}
		a.stallOnRepeatedHandshakeResponse(msg)
		if msg.MessageType == msgTypeAcknowledge {
			select {
			case a.ackReceived <- struct{}{}:
			default:
			}
			break
		}
	}

	a.mu.Lock()
	a.conn = conn
	a.mu.Unlock()

	a.dataLoop(ctx, conn)

	a.mu.Lock()
	a.conn = nil
	a.mu.Unlock()
	conn.Close(websocket.StatusNormalClosure, "")
}

func (a *Agent) sendHandshakeRequest(ctx context.Context, conn *websocket.Conn) error {
	payload, err := json.Marshal(HandshakeRequestPayload{
		AgentVersion: a.cfg.AgentVersion,
		RequestedClientActions: []RequestedClientAction{
			{ActionType: a.cfg.HandshakeAction},
		},
	})
	if err != nil {
		return err
	}
	var id [16]byte
	id[0] = 0xab
	msg := Message{
		MessageType:    msgTypeOutputStreamData,
		SequenceNumber: handshakeRequestSequenceNumber,
		Flags:          1,
		MessageID:      id,
		PayloadType:    payloadTypeHandshakeRequest,
		Payload:        payload,
	}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) sendHandshakeComplete(ctx context.Context, conn *websocket.Conn) error {
	payload, _ := json.Marshal(map[string]interface{}{
		"CustomerMessage":         "Session active.",
		"HandshakeTimeToComplete": 200000000,
	})
	var id [16]byte
	id[0] = 0xcd
	msg := Message{
		MessageType:    msgTypeOutputStreamData,
		SequenceNumber: handshakeCompleteSequenceNumber,
		Flags:          0,
		MessageID:      id,
		PayloadType:    payloadTypeHandshakeComplete,
		Payload:        payload,
	}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) dataLoop(ctx context.Context, conn *websocket.Conn) {
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		msg, err := decodeMsg(data)
		if err != nil {
			return
		}

		if msg.MessageType != msgTypeInputStreamData && msg.MessageType != msgTypeAcknowledge {
			return
		}

		a.stallOnRepeatedHandshakeResponse(msg)
		a.mu.Lock()
		a.received = append(a.received, msg)
		if a.stalled {
			a.mu.Unlock()
			continue
		}
		muxSelected := a.muxSelected
		inOrder := msg.MessageType == msgTypeInputStreamData && msg.SequenceNumber == a.inExpected
		if inOrder {
			a.inExpected++
		}
		a.mu.Unlock()

		if msg.MessageType == msgTypeInputStreamData {
			if a.cfg.OnData != nil && msg.PayloadType == payloadTypeOutput && !muxSelected && inOrder {
				resp := a.cfg.OnData(msg.Payload)
				if resp != nil {
					a.mu.Lock()
					seq := a.seqOut
					a.seqOut++
					a.mu.Unlock()
					var id [16]byte
					id[0] = byte(seq)
					out := Message{
						MessageType:    msgTypeOutputStreamData,
						SequenceNumber: seq,
						MessageID:      id,
						PayloadType:    payloadTypeOutput,
						Payload:        resp,
					}
					_ = conn.Write(ctx, websocket.MessageBinary, encodeMsg(out))
				}
			}
			if !a.cfg.SkipDataAck {
				ackPayload, _ := json.Marshal(AcknowledgeContent{
					AcknowledgedMessageType:           msg.MessageType,
					AcknowledgedMessageId:             uuidString(msg.MessageID),
					AcknowledgedMessageSequenceNumber: msg.SequenceNumber,
				})
				var ackID [16]byte
				ack := Message{
					MessageType: msgTypeAcknowledge,
					Flags:       3,
					MessageID:   ackID,
					PayloadType: payloadTypeOutput,
					Payload:     ackPayload,
				}
				_ = conn.Write(ctx, websocket.MessageBinary, encodeMsg(ack))
			}
		}
	}
}

func (a *Agent) SendFlag(ctx context.Context, flagValue uint32) error {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("ssmfake: no active connection")
	}
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, flagValue)
	var id [16]byte
	msg := Message{
		MessageType: msgTypeOutputStreamData,
		Flags:       2,
		MessageID:   id,
		PayloadType: payloadTypeFlag,
		Payload:     payload,
	}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) SendOutputWithID(ctx context.Context, seq int64, flags uint64, id [16]byte, payload []byte) error {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("ssmfake: no active connection")
	}
	msg := Message{
		MessageType:    msgTypeOutputStreamData,
		SequenceNumber: seq,
		Flags:          flags,
		MessageID:      id,
		PayloadType:    payloadTypeOutput,
		Payload:        payload,
	}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) SendAck(ctx context.Context, msg Message) error {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("ssmfake: no active connection")
	}
	payload, _ := json.Marshal(AcknowledgeContent{
		AcknowledgedMessageType:           msg.MessageType,
		AcknowledgedMessageId:             uuidString(msg.MessageID),
		AcknowledgedMessageSequenceNumber: msg.SequenceNumber,
	})
	var ackID [16]byte
	ack := Message{
		MessageType: msgTypeAcknowledge,
		Flags:       3,
		MessageID:   ackID,
		PayloadType: payloadTypeOutput,
		Payload:     payload,
	}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(ack))
}

func (a *Agent) SendPause(ctx context.Context) error {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("ssmfake: no active connection")
	}
	var id [16]byte
	msg := Message{MessageType: msgTypePausePublication, MessageID: id, PayloadType: payloadTypeOutput}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) SendStart(ctx context.Context) error {
	a.mu.Lock()
	conn := a.conn
	a.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("ssmfake: no active connection")
	}
	var id [16]byte
	msg := Message{MessageType: msgTypeStartPublication, MessageID: id, PayloadType: payloadTypeOutput}
	return conn.Write(ctx, websocket.MessageBinary, encodeMsg(msg))
}

func (a *Agent) WaitForConn(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		c := a.conn
		a.mu.Unlock()
		if c != nil {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func (a *Agent) WaitForAck(timeout time.Duration) bool {
	select {
	case <-a.ackReceived:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (a *Agent) OpenInput() *OpenDataChannelInput {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.openInput
}

func (a *Agent) HandshakeRespReceived() *HandshakeResponse {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.handshakeResp
}

func (a *Agent) Received() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Message, len(a.received))
	copy(out, a.received)
	return out
}

func (a *Agent) FirstMsgIsText() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.firstMsgIsText
}

func uuidWireEncode(id [16]byte) [16]byte {
	var w [16]byte
	copy(w[0:8], id[8:16])
	copy(w[8:16], id[0:8])
	return w
}

func uuidString(id [16]byte) string {
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

func encodeMsg(m Message) []byte {
	digest := sha256.Sum256(m.Payload)
	buf := make([]byte, hdrTotalLen+len(m.Payload))
	binary.BigEndian.PutUint32(buf[0:4], hdrBodyLen)
	for i := 0; i < 32; i++ {
		buf[4+i] = ' '
	}
	copy(buf[4:], m.MessageType)
	binary.BigEndian.PutUint32(buf[36:40], 1)
	binary.BigEndian.PutUint64(buf[40:48], uint64(time.Now().UnixMilli()))
	binary.BigEndian.PutUint64(buf[48:56], uint64(m.SequenceNumber))
	binary.BigEndian.PutUint64(buf[56:64], m.Flags)
	wid := uuidWireEncode(m.MessageID)
	copy(buf[64:80], wid[:])
	copy(buf[80:112], digest[:])
	binary.BigEndian.PutUint32(buf[112:116], m.PayloadType)
	binary.BigEndian.PutUint32(buf[116:120], uint32(len(m.Payload)))
	copy(buf[120:], m.Payload)
	return buf
}

func decodeMsg(data []byte) (Message, error) {
	if len(data) < hdrTotalLen {
		return Message{}, fmt.Errorf("ssmfake: message too short: %d", len(data))
	}
	hlen := binary.BigEndian.Uint32(data[0:4])
	if hlen != hdrBodyLen {
		return Message{}, fmt.Errorf("ssmfake: unexpected header length %d", hlen)
	}
	var m Message
	raw := data[4:36]
	end := 32
	for end > 0 && raw[end-1] == ' ' {
		end--
	}
	m.MessageType = string(raw[:end])
	m.SequenceNumber = int64(binary.BigEndian.Uint64(data[48:56]))
	m.Flags = binary.BigEndian.Uint64(data[56:64])
	var wid [16]byte
	copy(wid[:], data[64:80])
	var id [16]byte
	copy(id[0:8], wid[8:16])
	copy(id[8:16], wid[0:8])
	m.MessageID = id
	m.PayloadType = binary.BigEndian.Uint32(data[112:116])
	payloadLen := binary.BigEndian.Uint32(data[116:120])
	if len(data) < hdrTotalLen+int(payloadLen) {
		return Message{}, io.ErrUnexpectedEOF
	}
	m.Payload = make([]byte, payloadLen)
	copy(m.Payload, data[hdrTotalLen:hdrTotalLen+int(payloadLen)])
	digest := sha256.Sum256(m.Payload)
	var stored [32]byte
	copy(stored[:], data[80:112])
	if digest != stored {
		return Message{}, fmt.Errorf("ssmfake: digest mismatch")
	}
	return m, nil
}

func (a *Agent) stallOnRepeatedHandshakeResponse(msg Message) {
	if msg.MessageType != msgTypeInputStreamData || msg.PayloadType != payloadTypeHandshakeResponse {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stalled = true
}
