// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package kmc137 implements the binary KMC-to-KMAC-entity protocol from
// UNISIG SUBSET-137 v4.0.0 section 5. It deliberately lives beside the
// 3GPP MC KMS packages: the protocols solve different key-management
// problems and must not be conflated.
package kmc137

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/md4"
)

const (
	InterfaceVersion = 2
	HeaderSize       = 20
	MaxMessageSize   = 5000
	KMACLength       = 24
)

type MessageType uint8

const (
	CmdAddKeys MessageType = iota
	CmdDeleteKeys
	CmdDeleteAllKeys
	CmdUpdateKeyValidities
	CmdUpdateKeyEntities
	CmdRequestKeyOperation
	InqRequestKeyDBChecksum
	NotifKeyUpdateStatus
	NotifAckKeyUpdateStatus
	NotifSessionInit
	NotifEndOfUpdate
	NotifResponse
	NotifKeyOperationReqReceived
	NotifKeyDBChecksum
)

const (
	ResponseOK                  uint8 = 0
	ResponseRequestUnsupported  uint8 = 1
	ResponseMessageLength       uint8 = 2
	ResponseSenderMismatch      uint8 = 3
	ResponseReceiverMismatch    uint8 = 4
	ResponseUnsupportedVersion  uint8 = 5
	ResponseProcessingFailure   uint8 = 7
	ResponseSequenceMismatch    uint8 = 9
	ResponseTransactionMismatch uint8 = 10
	ResponseFormatError         uint8 = 11
)

const (
	ResultOK               uint8 = 0
	ResultUnknownKey       uint8 = 1
	ResultAlreadyInstalled uint8 = 3
)

// EntityID is ETCS-ID-EXP: one ETCS-ID type octet plus a three-octet ID.
type EntityID [4]byte

func ParseEntityID(value string) (EntityID, error) {
	var id EntityID
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != len(id) {
		return id, fmt.Errorf("kmc137: entity ID must be exactly 8 hex digits: %q", value)
	}
	copy(id[:], raw)
	return id, nil
}

func (id EntityID) String() string { return hex.EncodeToString(id[:]) }

// KeyID combines the issuing KMC ETCS-ID-EXP and its 32-bit serial number.
type KeyID struct {
	Issuer EntityID
	Serial uint32
}

func (id KeyID) marshal() []byte {
	b := make([]byte, 8)
	copy(b, id.Issuer[:])
	binary.BigEndian.PutUint32(b[4:], id.Serial)
	return b
}

func parseKeyID(b []byte) (KeyID, error) {
	var id KeyID
	if len(b) < 8 {
		return id, io.ErrUnexpectedEOF
	}
	copy(id.Issuer[:], b[:4])
	id.Serial = binary.BigEndian.Uint32(b[4:8])
	return id, nil
}

// KeyEntry mirrors K-STRUCT (section 5.3.4.1). Validity is the exact
// eight-byte BCD beginning/end pair from section 4.2.3.
type KeyEntry struct {
	ID        KeyID
	Recipient EntityID
	KMAC      [KMACLength]byte
	Peers     []EntityID
	Validity  [8]byte
}

type Header struct {
	Length      uint32
	Version     uint8
	Receiver    EntityID
	Sender      EntityID
	Transaction uint32
	Sequence    uint16
	Type        MessageType
}

type Message struct {
	Header Header
	Body   []byte
}

func writeMessage(w io.Writer, message Message) error {
	length := HeaderSize + len(message.Body)
	if length < HeaderSize || length > MaxMessageSize {
		return fmt.Errorf("kmc137: message length %d outside %d..%d", length, HeaderSize, MaxMessageSize)
	}
	b := make([]byte, length)
	binary.BigEndian.PutUint32(b[0:4], uint32(length))
	b[4] = message.Header.Version
	copy(b[5:9], message.Header.Receiver[:])
	copy(b[9:13], message.Header.Sender[:])
	binary.BigEndian.PutUint32(b[13:17], message.Header.Transaction)
	binary.BigEndian.PutUint16(b[17:19], message.Header.Sequence)
	b[19] = byte(message.Header.Type)
	copy(b[HeaderSize:], message.Body)
	_, err := w.Write(b)
	return err
}

func readMessage(r io.Reader) (Message, error) {
	var message Message
	header := make([]byte, HeaderSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return message, err
	}
	length := binary.BigEndian.Uint32(header[0:4])
	if length < HeaderSize || length > MaxMessageSize {
		return message, fmt.Errorf("kmc137: invalid message length %d", length)
	}
	message.Header.Length = length
	message.Header.Version = header[4]
	copy(message.Header.Receiver[:], header[5:9])
	copy(message.Header.Sender[:], header[9:13])
	message.Header.Transaction = binary.BigEndian.Uint32(header[13:17])
	message.Header.Sequence = binary.BigEndian.Uint16(header[17:19])
	message.Header.Type = MessageType(header[19])
	message.Body = make([]byte, int(length)-HeaderSize)
	if _, err := io.ReadFull(r, message.Body); err != nil {
		return Message{}, err
	}
	return message, nil
}

type Session struct {
	conn        net.Conn
	local       EntityID
	peer        EntityID
	sendSeq     uint16
	recvSeq     uint16
	initialised bool
	writeMu     sync.Mutex
}

func NewSession(conn net.Conn, local, peer EntityID) (*Session, error) {
	var seed [2]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	return &Session{conn: conn, local: local, peer: peer,
		sendSeq: binary.BigEndian.Uint16(seed[:])}, nil
}

// Initialise performs the mandatory bidirectional NOTIF_SESSION_INIT
// exchange. Both peers write first, so neither role can deadlock waiting.
func (s *Session) Initialise(appTimeout uint8) error {
	if appTimeout != 255 && (appTimeout < 5 || appTimeout > 254) {
		return fmt.Errorf("kmc137: application timeout %d outside 5..254 or 255", appTimeout)
	}
	body := []byte{1, InterfaceVersion, appTimeout}
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- s.sendWithSequence(NotifSessionInit, 0, body, s.sendSeq)
	}()
	message, err := readMessage(s.conn)
	if err != nil {
		return fmt.Errorf("kmc137: receive session init: %w", err)
	}
	if err := <-writeDone; err != nil {
		return fmt.Errorf("kmc137: send session init: %w", err)
	}
	if err := s.validateIdentity(message.Header); err != nil {
		return err
	}
	if message.Header.Type != NotifSessionInit || message.Header.Transaction != 0 {
		return fmt.Errorf("kmc137: first peer message must be NOTIF_SESSION_INIT with TN=0")
	}
	if len(message.Body) != 3 || message.Body[0] != 1 || message.Body[1] != InterfaceVersion {
		return fmt.Errorf("kmc137: peer supports no common interface version")
	}
	s.recvSeq = message.Header.Sequence
	s.initialised = true
	return nil
}

func (s *Session) validateIdentity(header Header) error {
	if header.Version != InterfaceVersion {
		return fmt.Errorf("kmc137: unsupported interface version %d", header.Version)
	}
	if header.Receiver != s.local {
		return fmt.Errorf("kmc137: receiver %s does not match local %s", header.Receiver, s.local)
	}
	if header.Sender != s.peer {
		return fmt.Errorf("kmc137: sender %s does not match authenticated peer %s", header.Sender, s.peer)
	}
	return nil
}

func (s *Session) sendWithSequence(messageType MessageType, transaction uint32, body []byte, sequence uint16) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeMessage(s.conn, Message{Header: Header{
		Version: InterfaceVersion, Receiver: s.peer, Sender: s.local,
		Transaction: transaction, Sequence: sequence, Type: messageType,
	}, Body: body})
}

func (s *Session) Send(messageType MessageType, transaction uint32, body []byte) error {
	if !s.initialised {
		return errors.New("kmc137: session is not initialised")
	}
	s.sendSeq++
	return s.sendWithSequence(messageType, transaction, body, s.sendSeq)
}

func (s *Session) Receive() (Message, error) {
	if !s.initialised {
		return Message{}, errors.New("kmc137: session is not initialised")
	}
	message, err := readMessage(s.conn)
	if err != nil {
		return Message{}, err
	}
	if err := s.validateIdentity(message.Header); err != nil {
		return Message{}, err
	}
	want := s.recvSeq + 1
	if message.Header.Sequence != want {
		return Message{}, fmt.Errorf("kmc137: sequence mismatch got=%d want=%d", message.Header.Sequence, want)
	}
	s.recvSeq = message.Header.Sequence
	return message, nil
}

func encodeKeyIDList(ids []KeyID) ([]byte, error) {
	if len(ids) < 1 || len(ids) > 500 {
		return nil, fmt.Errorf("kmc137: key identifier count %d outside 1..500", len(ids))
	}
	b := make([]byte, 2, 2+8*len(ids))
	binary.BigEndian.PutUint16(b, uint16(len(ids)))
	for _, id := range ids {
		b = append(b, id.marshal()...)
	}
	return b, nil
}

func encodeAddKeys(entries []KeyEntry) ([]byte, error) {
	if len(entries) < 1 || len(entries) > 97 {
		return nil, fmt.Errorf("kmc137: add-key count %d outside 1..97", len(entries))
	}
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, uint16(len(entries)))
	for _, entry := range entries {
		if len(entry.Peers) < 1 || len(entry.Peers) > 1000 {
			return nil, fmt.Errorf("kmc137: peer count %d outside 1..1000", len(entry.Peers))
		}
		b = append(b, KMACLength)
		b = append(b, entry.ID.marshal()...)
		b = append(b, entry.Recipient[:]...)
		b = append(b, entry.KMAC[:]...)
		var count [2]byte
		binary.BigEndian.PutUint16(count[:], uint16(len(entry.Peers)))
		b = append(b, count[:]...)
		for _, peer := range entry.Peers {
			b = append(b, peer[:]...)
		}
		b = append(b, entry.Validity[:]...)
	}
	return b, nil
}

func decodeAddKeys(body []byte) ([]KeyEntry, error) {
	if len(body) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.BigEndian.Uint16(body[:2]))
	if count < 1 || count > 97 {
		return nil, fmt.Errorf("kmc137: invalid add-key count %d", count)
	}
	offset := 2
	entries := make([]KeyEntry, 0, count)
	for entryIndex := 0; entryIndex < count; entryIndex++ {
		if offset+1+8+4+KMACLength+2 > len(body) || body[offset] != KMACLength {
			return nil, fmt.Errorf("kmc137: malformed K-STRUCT")
		}
		offset++
		id, err := parseKeyID(body[offset : offset+8])
		if err != nil {
			return nil, err
		}
		offset += 8
		entry := KeyEntry{ID: id}
		copy(entry.Recipient[:], body[offset:offset+4])
		offset += 4
		copy(entry.KMAC[:], body[offset:offset+KMACLength])
		offset += KMACLength
		peerCount := int(binary.BigEndian.Uint16(body[offset : offset+2]))
		offset += 2
		if peerCount < 1 || peerCount > 1000 || offset+4*peerCount+8 > len(body) {
			return nil, fmt.Errorf("kmc137: invalid K-STRUCT peer count %d", peerCount)
		}
		entry.Peers = make([]EntityID, peerCount)
		for i := 0; i < peerCount; i++ {
			copy(entry.Peers[i][:], body[offset:offset+4])
			offset += 4
		}
		copy(entry.Validity[:], body[offset:offset+8])
		offset += 8
		entries = append(entries, entry)
	}
	if offset != len(body) {
		return nil, fmt.Errorf("kmc137: %d trailing bytes in add-keys message", len(body)-offset)
	}
	return entries, nil
}

type validityUpdate struct {
	ID       KeyID
	Validity [8]byte
}

type entityUpdate struct {
	ID    KeyID
	Peers []EntityID
}

func encodeValidities(updates []validityUpdate) ([]byte, error) {
	if len(updates) < 1 || len(updates) > 250 {
		return nil, fmt.Errorf("kmc137: validity update count %d outside 1..250", len(updates))
	}
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, uint16(len(updates)))
	for _, update := range updates {
		b = append(b, update.ID.marshal()...)
		b = append(b, update.Validity[:]...)
	}
	return b, nil
}

func encodeEntities(updates []entityUpdate) ([]byte, error) {
	if len(updates) < 1 || len(updates) > 250 {
		return nil, fmt.Errorf("kmc137: entity update count %d outside 1..250", len(updates))
	}
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, uint16(len(updates)))
	for _, update := range updates {
		if len(update.Peers) < 1 || len(update.Peers) > 1000 {
			return nil, fmt.Errorf("kmc137: peer count %d outside 1..1000", len(update.Peers))
		}
		b = append(b, update.ID.marshal()...)
		var count [2]byte
		binary.BigEndian.PutUint16(count[:], uint16(len(update.Peers)))
		b = append(b, count[:]...)
		for _, peer := range update.Peers {
			b = append(b, peer[:]...)
		}
	}
	return b, nil
}

func decodeKeyIDs(body []byte, max int) ([]KeyID, error) {
	if len(body) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.BigEndian.Uint16(body[:2]))
	if count < 1 || count > max || len(body) != 2+8*count {
		return nil, fmt.Errorf("kmc137: malformed key identifier list")
	}
	ids := make([]KeyID, count)
	for i := 0; i < count; i++ {
		id, _ := parseKeyID(body[2+i*8:])
		ids[i] = id
	}
	return ids, nil
}

func decodeValidities(body []byte) ([]validityUpdate, error) {
	if len(body) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.BigEndian.Uint16(body[:2]))
	if count < 1 || count > 250 || len(body) != 2+16*count {
		return nil, fmt.Errorf("kmc137: malformed validity update list")
	}
	updates := make([]validityUpdate, 0, count)
	for i := 0; i < count; i++ {
		offset := 2 + i*16
		id, _ := parseKeyID(body[offset : offset+8])
		var validity [8]byte
		copy(validity[:], body[offset+8:offset+16])
		updates = append(updates, validityUpdate{ID: id, Validity: validity})
	}
	return updates, nil
}

func decodeEntities(body []byte) ([]entityUpdate, error) {
	if len(body) < 2 {
		return nil, io.ErrUnexpectedEOF
	}
	count := int(binary.BigEndian.Uint16(body[:2]))
	if count < 1 || count > 250 {
		return nil, fmt.Errorf("kmc137: invalid entity update count %d", count)
	}
	offset := 2
	updates := make([]entityUpdate, 0, count)
	for updateIndex := 0; updateIndex < count; updateIndex++ {
		if offset+10 > len(body) {
			return nil, io.ErrUnexpectedEOF
		}
		id, _ := parseKeyID(body[offset : offset+8])
		offset += 8
		peerCount := int(binary.BigEndian.Uint16(body[offset : offset+2]))
		offset += 2
		if peerCount < 1 || peerCount > 1000 || offset+4*peerCount > len(body) {
			return nil, fmt.Errorf("kmc137: invalid entity peer count %d", peerCount)
		}
		peers := make([]EntityID, peerCount)
		for i := 0; i < peerCount; i++ {
			copy(peers[i][:], body[offset:offset+4])
			offset += 4
		}
		updates = append(updates, entityUpdate{ID: id, Peers: peers})
	}
	if offset != len(body) {
		return nil, fmt.Errorf("kmc137: trailing bytes in entity update")
	}
	return updates, nil
}

func encodeResponse(response uint8, results []uint8) []byte {
	b := make([]byte, 3+len(results))
	b[0] = response
	binary.BigEndian.PutUint16(b[1:3], uint16(len(results)))
	copy(b[3:], results)
	return b
}

func decodeResponse(body []byte) (uint8, []uint8, error) {
	if len(body) < 3 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	count := int(binary.BigEndian.Uint16(body[1:3]))
	if len(body) != 3+count || (body[0] != ResponseOK && count != 0) {
		return 0, nil, fmt.Errorf("kmc137: malformed NOTIF_RESPONSE")
	}
	return body[0], append([]uint8(nil), body[3:]...), nil
}

type Store struct {
	mu        sync.RWMutex
	entries   map[KeyID]KeyEntry
	added     uint64
	updated   uint64
	deleted   uint64
	checksums uint64
}

func NewStore() *Store { return &Store{entries: make(map[KeyID]KeyEntry)} }

func (s *Store) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{"keys": len(s.entries), "added": s.added,
		"updated": s.updated, "deleted": s.deleted, "checksums": s.checksums}
}

func (s *Store) add(entries []KeyEntry, local EntityID) []uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := make([]uint8, len(entries))
	for i, entry := range entries {
		if entry.Recipient != local {
			results[i] = 5
			continue
		}
		if _, exists := s.entries[entry.ID]; exists {
			results[i] = ResultAlreadyInstalled
			continue
		}
		entry.Peers = append([]EntityID(nil), entry.Peers...)
		s.entries[entry.ID] = entry
		s.added++
	}
	return results
}

func (s *Store) remove(ids []KeyID) []uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := make([]uint8, len(ids))
	for i, id := range ids {
		if _, exists := s.entries[id]; !exists {
			results[i] = ResultUnknownKey
			continue
		}
		delete(s.entries, id)
		s.deleted++
	}
	return results
}

func (s *Store) removeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted += uint64(len(s.entries))
	clear(s.entries)
}

func (s *Store) updateValidities(updates []validityUpdate) []uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := make([]uint8, 0, len(updates))
	for _, update := range updates {
		entry, exists := s.entries[update.ID]
		if !exists {
			results = append(results, ResultUnknownKey)
			continue
		}
		entry.Validity = update.Validity
		s.entries[update.ID] = entry
		s.updated++
		results = append(results, ResultOK)
	}
	return results
}

func (s *Store) updateEntities(updates []entityUpdate) []uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := make([]uint8, 0, len(updates))
	for _, update := range updates {
		entry, exists := s.entries[update.ID]
		if !exists {
			results = append(results, ResultUnknownKey)
			continue
		}
		entry.Peers = append([]EntityID(nil), update.Peers...)
		s.entries[update.ID] = entry
		s.updated++
		results = append(results, ResultOK)
	}
	return results
}

func (s *Store) Checksum() [20]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out [20]byte
	for _, entry := range s.entries {
		body := []byte{KMACLength}
		body = append(body, entry.ID.marshal()...)
		var count [2]byte
		binary.BigEndian.PutUint16(count[:], uint16(len(entry.Peers)))
		body = append(body, count[:]...)
		for _, peer := range entry.Peers {
			body = append(body, peer[:]...)
		}
		body = append(body, entry.Validity[:]...)
		hasher := md4.New()
		_, _ = hasher.Write(body)
		hash := hasher.Sum(nil)
		for i := range hash {
			out[4+i] ^= hash[i]
		}
	}
	s.checksums++
	return out
}

// ServeEntity runs the KMAC-entity side until NOTIF_END_OF_UPDATE.
func ServeEntity(ctx context.Context, conn net.Conn, local, home EntityID, store *Store) error {
	_ = conn.SetDeadline(time.Now().Add(2 * time.Minute))
	session, err := NewSession(conn, local, home)
	if err != nil {
		return err
	}
	if err := session.Initialise(255); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		message, err := session.Receive()
		if err != nil {
			return err
		}
		var responseType = NotifResponse
		var responseBody []byte
		switch message.Header.Type {
		case CmdAddKeys:
			entries, decodeErr := decodeAddKeys(message.Body)
			if decodeErr != nil {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				responseBody = encodeResponse(ResponseOK, store.add(entries, local))
			}
		case CmdDeleteKeys:
			ids, decodeErr := decodeKeyIDs(message.Body, 500)
			if decodeErr != nil {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				responseBody = encodeResponse(ResponseOK, store.remove(ids))
			}
		case CmdDeleteAllKeys:
			if len(message.Body) != 0 {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				store.removeAll()
				responseBody = encodeResponse(ResponseOK, nil)
			}
		case CmdUpdateKeyValidities:
			updates, decodeErr := decodeValidities(message.Body)
			if decodeErr != nil {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				responseBody = encodeResponse(ResponseOK, store.updateValidities(updates))
			}
		case CmdUpdateKeyEntities:
			updates, decodeErr := decodeEntities(message.Body)
			if decodeErr != nil {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				responseBody = encodeResponse(ResponseOK, store.updateEntities(updates))
			}
		case InqRequestKeyDBChecksum:
			if len(message.Body) != 0 {
				responseBody = encodeResponse(ResponseFormatError, nil)
			} else {
				checksum := store.Checksum()
				responseType = NotifKeyDBChecksum
				responseBody = checksum[:]
			}
		case NotifEndOfUpdate:
			if message.Header.Transaction != 0 || len(message.Body) != 0 {
				return fmt.Errorf("kmc137: malformed NOTIF_END_OF_UPDATE")
			}
			return nil
		default:
			responseBody = encodeResponse(ResponseRequestUnsupported, nil)
		}
		if err := session.Send(responseType, message.Header.Transaction, responseBody); err != nil {
			return err
		}
	}
}

type ExerciseResult struct {
	AddResults      []int  `json:"addResults"`
	ValidityResults []int  `json:"validityResults"`
	EntityResults   []int  `json:"entityResults"`
	DeleteResults   []int  `json:"deleteResults"`
	ChecksumBefore  string `json:"checksumBeforeDelete"`
	ChecksumAfter   string `json:"checksumAfterDelete"`
}

func resultInts(values []uint8) []int {
	out := make([]int, len(values))
	for i, value := range values {
		out[i] = int(value)
	}
	return out
}

func expectResponse(session *Session, transaction uint32, expected MessageType) (Message, error) {
	message, err := session.Receive()
	if err != nil {
		return Message{}, err
	}
	if message.Header.Transaction != transaction {
		return Message{}, fmt.Errorf("kmc137: response TN=%d, want %d", message.Header.Transaction, transaction)
	}
	if message.Header.Type != expected {
		return Message{}, fmt.Errorf("kmc137: response type=%d, want %d", message.Header.Type, expected)
	}
	return message, nil
}

func sendCommand(session *Session, messageType MessageType, transaction uint32, body []byte) ([]uint8, error) {
	if err := session.Send(messageType, transaction, body); err != nil {
		return nil, err
	}
	message, err := expectResponse(session, transaction, NotifResponse)
	if err != nil {
		return nil, err
	}
	response, results, err := decodeResponse(message.Body)
	if err != nil {
		return nil, err
	}
	if response != ResponseOK {
		return nil, fmt.Errorf("kmc137: command %d returned response %d", messageType, response)
	}
	for _, result := range results {
		if result != ResultOK {
			return results, fmt.Errorf("kmc137: command %d item result %d", messageType, result)
		}
	}
	return results, nil
}

// ExerciseKMACEntity runs the complete KMC-to-entity lifecycle used by the
// conformance campaign: add, update validity, update peers, checksum,
// delete, empty checksum, and clean end-of-update.
func ExerciseKMACEntity(ctx context.Context, conn net.Conn, home, entity EntityID,
	entry KeyEntry, updatedValidity [8]byte, updatedPeers []EntityID) (ExerciseResult, error) {
	var result ExerciseResult
	_ = conn.SetDeadline(time.Now().Add(2 * time.Minute))
	session, err := NewSession(conn, home, entity)
	if err != nil {
		return result, err
	}
	if err := session.Initialise(120); err != nil {
		return result, err
	}
	transaction := uint32(1)
	addBody, err := encodeAddKeys([]KeyEntry{entry})
	if err != nil {
		return result, err
	}
	results, err := sendCommand(session, CmdAddKeys, transaction, addBody)
	if err != nil {
		return result, err
	}
	result.AddResults = resultInts(results)
	transaction++
	validityBody, _ := encodeValidities([]validityUpdate{{
		ID: entry.ID, Validity: updatedValidity,
	}})
	results, err = sendCommand(session, CmdUpdateKeyValidities, transaction, validityBody)
	if err != nil {
		return result, err
	}
	result.ValidityResults = resultInts(results)
	transaction++
	entityBody, _ := encodeEntities([]entityUpdate{{
		ID: entry.ID, Peers: updatedPeers,
	}})
	results, err = sendCommand(session, CmdUpdateKeyEntities, transaction, entityBody)
	if err != nil {
		return result, err
	}
	result.EntityResults = resultInts(results)
	transaction++
	if err = session.Send(InqRequestKeyDBChecksum, transaction, nil); err != nil {
		return result, err
	}
	checksumMessage, err := expectResponse(session, transaction, NotifKeyDBChecksum)
	if err != nil || len(checksumMessage.Body) != 20 {
		return result, fmt.Errorf("kmc137: checksum response: %w", err)
	}
	result.ChecksumBefore = hex.EncodeToString(checksumMessage.Body)
	transaction++
	deleteBody, _ := encodeKeyIDList([]KeyID{entry.ID})
	results, err = sendCommand(session, CmdDeleteKeys, transaction, deleteBody)
	if err != nil {
		return result, err
	}
	result.DeleteResults = resultInts(results)
	transaction++
	if err = session.Send(InqRequestKeyDBChecksum, transaction, nil); err != nil {
		return result, err
	}
	emptyMessage, err := expectResponse(session, transaction, NotifKeyDBChecksum)
	if err != nil || len(emptyMessage.Body) != 20 {
		return result, fmt.Errorf("kmc137: empty checksum response: %w", err)
	}
	result.ChecksumAfter = hex.EncodeToString(emptyMessage.Body)
	if result.ChecksumAfter != "0000000000000000000000000000000000000000" {
		return result, fmt.Errorf("kmc137: database not empty after deletion: %s", result.ChecksumAfter)
	}
	if err := session.Send(NotifEndOfUpdate, 0, nil); err != nil {
		return result, err
	}
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	default:
		return result, nil
	}
}
