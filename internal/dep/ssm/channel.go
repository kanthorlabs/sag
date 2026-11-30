package ssm

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
)

var processID = generateClientID()

func generateClientID() string {
	return uuidString(newUUID())
}

type openDataChannelPayload struct {
	MessageSchemaVersion string `json:"MessageSchemaVersion"`
	RequestId            string `json:"RequestId"`
	TokenValue           string `json:"TokenValue"`
	ClientId             string `json:"ClientId"`
	ClientVersion        string `json:"ClientVersion"`
}

type handshakeReqPayload struct {
	AgentVersion           string                  `json:"AgentVersion"`
	RequestedClientActions []requestedClientAction `json:"RequestedClientActions"`
}

type requestedClientAction struct {
	ActionType       string          `json:"ActionType"`
	ActionParameters json.RawMessage `json:"ActionParameters"`
}

type handshakeRespPayload struct {
	ClientVersion          string                  `json:"ClientVersion"`
	ProcessedClientActions []processedClientAction `json:"ProcessedClientActions"`
	Errors                 []string                `json:"Errors"`
}

type processedClientAction struct {
	ActionType   string      `json:"ActionType"`
	ActionStatus int         `json:"ActionStatus"`
	ActionResult interface{} `json:"ActionResult"`
	Error        string      `json:"Error"`
}

type acknowledgeContent struct {
	AcknowledgedMessageType           string `json:"AcknowledgedMessageType"`
	AcknowledgedMessageId             string `json:"AcknowledgedMessageId"`
	AcknowledgedMessageSequenceNumber int64  `json:"AcknowledgedMessageSequenceNumber"`
	IsSequentialMessage               bool   `json:"IsSequentialMessage"`
}

type readItem struct {
	data []byte
	err  error
}

const maxRetxAttempts = 3000

type outBufEntry struct {
	encoded  []byte
	lastSent time.Time
	attempts int
}

type channelConn struct {
	ws     *websocket.Conn
	wsCtx  context.Context
	cancel context.CancelFunc

	readMu     sync.Mutex
	readQueue  chan readItem
	readBuf    []byte
	inExpected int64
	inBuf      map[int64][]byte
	readDL     *connDeadline

	writeMu   sync.Mutex
	pauseCond *sync.Cond
	paused    bool
	seqOut    int64
	closed    bool
	outBuf    map[int64]outBufEntry
	writeDL   *connDeadline

	agentVersion string
	connHost     string
	connPort     string

	pingInterval time.Duration
	retxInterval time.Duration
	pingNotify   chan<- struct{}

	stopCh chan struct{}
	wg     sync.WaitGroup
}

func openChannel(ctx context.Context, streamURL, tokenValue, connHost, connPort string, opts channelOpts) (*channelConn, error) {
	wsCtx, cancel := context.WithCancel(context.Background())

	ws, _, err := websocket.Dial(wsCtx, streamURL, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("ssm: websocket dial: %w", err)
	}
	ws.SetReadLimit(32 * 1024 * 1024)

	pingInterval := opts.pingInterval
	if pingInterval == 0 {
		pingInterval = 5 * time.Minute
	}
	retxInterval := opts.retxInterval
	if retxInterval == 0 {
		retxInterval = time.Second
	}

	c := &channelConn{
		ws:           ws,
		wsCtx:        wsCtx,
		cancel:       cancel,
		readQueue:    make(chan readItem, 256),
		inBuf:        make(map[int64][]byte),
		outBuf:       make(map[int64]outBufEntry),
		connHost:     connHost,
		connPort:     connPort,
		pingInterval: pingInterval,
		retxInterval: retxInterval,
		pingNotify:   opts.pingNotify,
		stopCh:       make(chan struct{}),
		readDL:       newConnDeadline(),
		writeDL:      newConnDeadline(),
	}
	c.pauseCond = sync.NewCond(&c.writeMu)

	if err := c.handshake(ctx, tokenValue); err != nil {
		cancel()
		ws.Close(websocket.StatusNormalClosure, "")
		return nil, err
	}

	c.wg.Add(3)
	go c.readLoop()
	go c.pingLoop()
	go c.retxLoop()

	return c, nil
}

func (c *channelConn) handshake(ctx context.Context, tokenValue string) error {
	openPayload, err := json.Marshal(openDataChannelPayload{
		MessageSchemaVersion: "1.0",
		RequestId:            uuidString(newUUID()),
		TokenValue:           tokenValue,
		ClientId:             processID,
		ClientVersion:        basicPortForwardingClientVersion,
	})
	if err != nil {
		return fmt.Errorf("ssm: marshal open_data_channel: %w", err)
	}

	if err := c.ws.Write(ctx, websocket.MessageText, openPayload); err != nil {
		return fmt.Errorf("ssm: send open_data_channel: %w", err)
	}

	for {
		_, data, err := c.ws.Read(ctx)
		if err != nil {
			return fmt.Errorf("ssm: read handshake: %w", err)
		}
		msg, err := decodeMsg(data)
		if err != nil {
			return fmt.Errorf("ssm: decode handshake: %w", err)
		}

		if msg.MessageType == msgTypeChannelClosed {
			return fmt.Errorf("ssm: channel closed during handshake")
		}

		if msg.MessageType == msgTypeOutputStreamData {
			if msg.SequenceNumber < c.inExpected {
				if err := c.sendAckMsg(ctx, msg); err != nil {
					return fmt.Errorf("ssm: ack repeated handshake message: %w", err)
				}
				continue
			}
			c.inExpected = msg.SequenceNumber + 1
			switch msg.PayloadType {
			case payloadTypeHandshakeRequest:
				if err := c.sendAckMsg(ctx, msg); err != nil {
					return fmt.Errorf("ssm: ack handshake_request: %w", err)
				}
				if err := c.sendHandshakeResp(ctx, msg); err != nil {
					return err
				}
			case payloadTypeHandshakeComplete:
				if err := c.sendAckMsg(ctx, msg); err != nil {
					return fmt.Errorf("ssm: ack handshake_complete: %w", err)
				}
				return nil
			}
		}
	}
}

func (c *channelConn) sendHandshakeResp(ctx context.Context, req agentMsg) error {
	var hReq handshakeReqPayload
	if err := json.Unmarshal(req.Payload, &hReq); err != nil {
		return fmt.Errorf("ssm: decode handshake_request: %w", err)
	}

	c.agentVersion = hReq.AgentVersion

	const (
		actionStatusSuccess     = 1
		actionStatusUnsupported = 3
	)

	processed := make([]processedClientAction, 0, len(hReq.RequestedClientActions))
	for _, a := range hReq.RequestedClientActions {
		status := actionStatusUnsupported
		if a.ActionType == "SessionType" {
			status = actionStatusSuccess
		}
		processed = append(processed, processedClientAction{
			ActionType:   a.ActionType,
			ActionStatus: status,
			ActionResult: nil,
			Error:        "",
		})
	}

	respPayload, err := json.Marshal(handshakeRespPayload{
		ClientVersion:          basicPortForwardingClientVersion,
		ProcessedClientActions: processed,
		Errors:                 []string{},
	})
	if err != nil {
		return fmt.Errorf("ssm: marshal handshake_response: %w", err)
	}

	resp := agentMsg{
		MessageType:    msgTypeInputStreamData,
		SequenceNumber: c.seqOut,
		PayloadType:    payloadTypeHandshakeResponse,
		Payload:        respPayload,
	}
	encoded := encodeMsg(resp)
	if err := c.ws.Write(ctx, websocket.MessageBinary, encoded); err != nil {
		return fmt.Errorf("ssm: send handshake_response: %w", err)
	}
	c.seqOut++
	return nil
}

func (c *channelConn) sendAckMsg(ctx context.Context, msg agentMsg) error {
	payload, err := json.Marshal(acknowledgeContent{
		AcknowledgedMessageType:           msg.MessageType,
		AcknowledgedMessageId:             uuidString(msg.MessageID),
		AcknowledgedMessageSequenceNumber: msg.SequenceNumber,
		IsSequentialMessage:               true,
	})
	if err != nil {
		return err
	}
	ack := agentMsg{
		MessageType: msgTypeAcknowledge,
		Flags:       3,
		PayloadType: payloadTypeOutput,
		Payload:     payload,
	}
	return c.ws.Write(ctx, websocket.MessageBinary, encodeMsg(ack))
}

func (c *channelConn) readLoop() {
	defer c.wg.Done()
	for {
		_, data, err := c.ws.Read(c.wsCtx)
		if err != nil {
			select {
			case <-c.stopCh:
			default:
				c.enqueueRead(readItem{err: err})
			}
			return
		}

		msg, err := decodeMsg(data)
		if err != nil {
			c.enqueueRead(readItem{err: err})
			return
		}

		switch msg.MessageType {
		case msgTypeOutputStreamData:
			_ = c.sendAckMsg(c.wsCtx, msg)
			if msg.PayloadType == payloadTypeFlag {
				c.handleFlag(msg)
				continue
			}
			c.bufferIncoming(msg)

		case msgTypeAcknowledge:
			c.processAck(msg)

		case msgTypeChannelClosed:
			c.enqueueRead(readItem{err: io.EOF})
			return

		case msgTypePausePublication:
			c.writeMu.Lock()
			c.paused = true
			c.writeMu.Unlock()

		case msgTypeStartPublication:
			c.writeMu.Lock()
			c.paused = false
			c.pauseCond.Broadcast()
			c.writeMu.Unlock()
		}
	}
}

func (c *channelConn) handleFlag(msg agentMsg) {
	if len(msg.Payload) < 4 {
		c.enqueueRead(readItem{err: fmt.Errorf("ssm: short flag payload")})
		return
	}
	flag := binary.BigEndian.Uint32(msg.Payload[:4])
	switch flag {
	case flagDisconnectToPort, flagTerminateSession:
		c.enqueueRead(readItem{err: io.EOF})
	case flagConnectToPortError:
		c.enqueueRead(readItem{err: fmt.Errorf("aws ssm: agent could not connect to remote host %s:%s", c.connHost, c.connPort)})
	default:
		c.enqueueRead(readItem{err: fmt.Errorf("ssm: unknown flag %d", flag)})
	}
}

func (c *channelConn) bufferIncoming(msg agentMsg) {
	if msg.SequenceNumber < c.inExpected {
		return
	}
	c.inBuf[msg.SequenceNumber] = msg.Payload

	for {
		payload, ok := c.inBuf[c.inExpected]
		if !ok {
			break
		}
		delete(c.inBuf, c.inExpected)
		c.inExpected++
		select {
		case c.readQueue <- readItem{data: payload}:
		case <-c.stopCh:
			return
		}
	}
}

func (c *channelConn) processAck(msg agentMsg) {
	var ack acknowledgeContent
	if err := json.Unmarshal(msg.Payload, &ack); err != nil {
		return
	}
	c.writeMu.Lock()
	delete(c.outBuf, ack.AcknowledgedMessageSequenceNumber)
	c.writeMu.Unlock()
}

func (c *channelConn) enqueueRead(item readItem) {
	select {
	case c.readQueue <- item:
	case <-c.stopCh:
	}
}

func (c *channelConn) pingLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(c.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := c.ws.Ping(c.wsCtx); err == nil && c.pingNotify != nil {
				select {
				case c.pingNotify <- struct{}{}:
				default:
				}
			}
		case <-c.stopCh:
			return
		}
	}
}

func (c *channelConn) retxLoop() {
	defer c.wg.Done()
	ticker := time.NewTicker(c.retxInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.retransmitPending()
		case <-c.stopCh:
			return
		}
	}
}

func (c *channelConn) retransmitPending() {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if len(c.outBuf) == 0 {
		return
	}
	var oldest int64 = -1
	for seq := range c.outBuf {
		if oldest < 0 || seq < oldest {
			oldest = seq
		}
	}
	entry := c.outBuf[oldest]
	now := time.Now()
	if now.Sub(entry.lastSent) < c.retxInterval {
		return
	}
	entry.attempts++
	if entry.attempts >= maxRetxAttempts {
		delete(c.outBuf, oldest)
		c.enqueueRead(readItem{err: fmt.Errorf("ssm: stream message %d unacknowledged after max retransmits", oldest)})
		return
	}
	_ = c.ws.Write(c.wsCtx, websocket.MessageBinary, entry.encoded)
	entry.lastSent = now
	c.outBuf[oldest] = entry
}

func (c *channelConn) Read(b []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	expired := c.readDL.wait()
	if isClosedChan(expired) {
		return 0, os.ErrDeadlineExceeded
	}

	if len(c.readBuf) > 0 {
		n := copy(b, c.readBuf)
		c.readBuf = c.readBuf[n:]
		return n, nil
	}

	select {
	case item, ok := <-c.readQueue:
		if !ok {
			return 0, io.EOF
		}
		if item.err != nil {
			return 0, item.err
		}
		n := copy(b, item.data)
		if n < len(item.data) {
			c.readBuf = make([]byte, len(item.data)-n)
			copy(c.readBuf, item.data[n:])
		}
		return n, nil
	case <-expired:
		return 0, os.ErrDeadlineExceeded
	case <-c.wsCtx.Done():
		return 0, c.wsCtx.Err()
	}
}

func (c *channelConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}

	expired := c.writeDL.wait()
	writeCtx, cancel := context.WithCancel(c.wsCtx)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-expired:
			cancel()
			c.writeMu.Lock()
			c.pauseCond.Broadcast()
			c.writeMu.Unlock()
		case <-done:
		}
	}()

	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	for c.paused && !c.closed && !isClosedChan(expired) {
		c.pauseCond.Wait()
	}

	if c.closed {
		return 0, net.ErrClosed
	}
	if isClosedChan(expired) {
		return 0, os.ErrDeadlineExceeded
	}

	payload := make([]byte, len(b))
	copy(payload, b)

	seq := c.seqOut
	c.seqOut++

	msg := agentMsg{
		MessageType:    msgTypeInputStreamData,
		SequenceNumber: seq,
		PayloadType:    payloadTypeOutput,
		Payload:        payload,
	}
	encoded := encodeMsg(msg)

	c.outBuf[seq] = outBufEntry{encoded: encoded, lastSent: time.Now()}

	if err := c.ws.Write(writeCtx, websocket.MessageBinary, encoded); err != nil {
		delete(c.outBuf, seq)
		c.seqOut--
		if isClosedChan(expired) {
			return 0, os.ErrDeadlineExceeded
		}
		return 0, err
	}
	return len(b), nil
}

func (c *channelConn) Close() error {
	c.writeMu.Lock()
	if c.closed {
		c.writeMu.Unlock()
		return nil
	}
	c.closed = true
	c.writeMu.Unlock()

	close(c.stopCh)

	c.writeMu.Lock()
	c.pauseCond.Broadcast()
	flagSeq := c.seqOut
	c.seqOut++
	c.writeMu.Unlock()

	if versionGT(c.agentVersion, "2.3.722.0") {
		flagPayload := make([]byte, 4)
		binary.BigEndian.PutUint32(flagPayload, flagTerminateSession)
		flagMsg := agentMsg{
			MessageType:    msgTypeInputStreamData,
			SequenceNumber: flagSeq,
			PayloadType:    payloadTypeFlag,
			Payload:        flagPayload,
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.ws.Write(ctx, websocket.MessageBinary, encodeMsg(flagMsg))
	}

	_ = c.ws.Close(websocket.StatusNormalClosure, "")
	c.cancel()
	c.wg.Wait()
	return nil
}

func versionGT(a, b string) bool {
	av := parseVersion(a)
	bv := parseVersion(b)
	for i := range av {
		if i >= len(bv) {
			return true
		}
		if av[i] > bv[i] {
			return true
		}
		if av[i] < bv[i] {
			return false
		}
	}
	return false
}

func parseVersion(s string) []int {
	parts := make([]int, 0, 4)
	n := 0
	started := false
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
			started = true
		} else if c == '.' {
			if started {
				parts = append(parts, n)
			}
			n = 0
			started = false
		}
	}
	if started {
		parts = append(parts, n)
	}
	return parts
}

func (c *channelConn) LocalAddr() net.Addr  { return ssmAddr{} }
func (c *channelConn) RemoteAddr() net.Addr { return ssmAddr{} }

func (c *channelConn) SetDeadline(t time.Time) error {
	c.readDL.set(t)
	c.writeDL.set(t)
	return nil
}

func (c *channelConn) SetReadDeadline(t time.Time) error {
	c.readDL.set(t)
	return nil
}

func (c *channelConn) SetWriteDeadline(t time.Time) error {
	c.writeDL.set(t)
	return nil
}

type ssmAddr struct{}

func (ssmAddr) Network() string { return "tcp" }
func (ssmAddr) String() string  { return "ssm-channel" }

type channelOpts struct {
	pingInterval time.Duration
	retxInterval time.Duration
	pingNotify   chan<- struct{}
}
