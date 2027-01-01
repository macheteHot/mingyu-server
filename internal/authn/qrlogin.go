package authn

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"time"
)

const (
	// QRLoginTTL is how long a QR login code stays valid after creation.
	QRLoginTTL = 120 * time.Second

	qrLoginRetention   = 5 * time.Minute
	qrLoginMaxSessions = 2048

	QRLoginPending   = "pending"
	QRLoginScanned   = "scanned"
	QRLoginConfirmed = "confirmed"
	QRLoginConsumed  = "consumed"
	QRLoginExpired   = "expired"
)

var (
	ErrQRLoginInvalid      = errors.New("qr login is invalid or expired")
	ErrQRLoginUsed         = errors.New("qr login has already been used")
	ErrQRLoginNotConfirmed = errors.New("qr login has not been confirmed")
)

// QRLoginStart is the secret bundle returned to the device that displays the
// QR code. Only Ticket goes into the QR image; Secret stays on the waiting
// device and authorizes status streaming and claiming the login.
type QRLoginStart struct {
	ID        string
	Secret    string
	Ticket    string
	ExpiresAt time.Time
}

// QRLoginState is the public state of one QR login session. UserID is only
// populated internally after confirmation and is never sent in status events.
type QRLoginState struct {
	Status    string
	ExpiresAt time.Time
	UserID    string
}

type qrLoginSession struct {
	id         string
	secretHash string
	ticketHash string
	expiresAt  time.Time
	status     string
	userID     string
	watchers   map[chan struct{}]struct{}
}

func (q *qrLoginSession) notifyLocked() {
	for ch := range q.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (s *Service) expireQRLocked(q *qrLoginSession, now time.Time) {
	if q.status == QRLoginConsumed || q.status == QRLoginExpired {
		return
	}
	if !q.expiresAt.After(now) {
		q.status = QRLoginExpired
		q.notifyLocked()
	}
}

func (q *qrLoginSession) snapshotLocked(now time.Time) QRLoginState {
	status := q.status
	if status != QRLoginConsumed && status != QRLoginExpired && !q.expiresAt.After(now) {
		status = QRLoginExpired
	}
	return QRLoginState{Status: status, ExpiresAt: q.expiresAt, UserID: q.userID}
}

func (s *Service) initQRLocked() {
	if s.qrSessions == nil {
		s.qrSessions = map[string]*qrLoginSession{}
	}
	if s.qrTickets == nil {
		s.qrTickets = map[string]string{}
	}
}

func (s *Service) pruneQRLocked(now time.Time) {
	for id, sess := range s.qrSessions {
		if now.Sub(sess.expiresAt) > qrLoginRetention {
			delete(s.qrSessions, id)
			delete(s.qrTickets, sess.ticketHash)
		}
	}
}

// StartQRLogin creates a new pending QR login session. No user is bound until
// an authenticated phone confirms the ticket embedded in the QR code.
func (s *Service) StartQRLogin() (*QRLoginStart, error) {
	if s == nil {
		return nil, ErrBadRequest
	}
	id, _, err := NewOpaqueToken(16)
	if err != nil {
		return nil, err
	}
	secret, secretHash, err := NewOpaqueToken(32)
	if err != nil {
		return nil, err
	}
	ticket, ticketHash, err := NewOpaqueToken(32)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	expiresAt := now.Add(QRLoginTTL)

	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	s.initQRLocked()
	s.pruneQRLocked(now)
	if len(s.qrSessions) >= qrLoginMaxSessions {
		// Evict the session closest to expiry so a burst cannot grow memory
		// without bound. Normal clients create at most one per QR refresh.
		var oldestID string
		var oldest time.Time
		for sid, sess := range s.qrSessions {
			if oldestID == "" || sess.expiresAt.Before(oldest) {
				oldestID = sid
				oldest = sess.expiresAt
			}
		}
		if oldestID != "" {
			if old := s.qrSessions[oldestID]; old != nil {
				delete(s.qrTickets, old.ticketHash)
			}
			delete(s.qrSessions, oldestID)
		}
	}
	sess := &qrLoginSession{
		id:         id,
		secretHash: secretHash,
		ticketHash: ticketHash,
		expiresAt:  expiresAt,
		status:     QRLoginPending,
		watchers:   map[chan struct{}]struct{}{},
	}
	s.qrSessions[id] = sess
	s.qrTickets[ticketHash] = id
	return &QRLoginStart{ID: id, Secret: secret, Ticket: ticket, ExpiresAt: expiresAt}, nil
}

// FindQRLogin resolves a scanned ticket and marks a pending session as
// scanned so the waiting device can update its UI before confirmation.
func (s *Service) ScanQRLogin(ticket string) (QRLoginState, error) {
	ticket = strings.TrimSpace(ticket)
	if s == nil || ticket == "" {
		return QRLoginState{}, ErrQRLoginInvalid
	}
	ticketHash := HashToken(ticket)
	now := time.Now()
	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	s.initQRLocked()
	id, ok := s.qrTickets[ticketHash]
	if !ok {
		return QRLoginState{}, ErrQRLoginInvalid
	}
	sess := s.qrSessions[id]
	if sess == nil || sess.ticketHash != ticketHash {
		delete(s.qrTickets, ticketHash)
		return QRLoginState{}, ErrQRLoginInvalid
	}
	s.expireQRLocked(sess, now)
	if sess.status == QRLoginPending {
		sess.status = QRLoginScanned
		sess.notifyLocked()
	}
	state := sess.snapshotLocked(now)
	if state.Status == QRLoginExpired {
		return state, ErrQRLoginInvalid
	}
	return state, nil
}

// ConfirmQRLogin binds an authenticated existing user to a scanned QR login.
// The phone session stays active; the waiting device can now claim its own
// session as that user.
func (s *Service) ConfirmQRLogin(ctx context.Context, ticket, userID, username, ip, ua string) (QRLoginState, error) {
	ticket = strings.TrimSpace(ticket)
	if s == nil || ticket == "" || strings.TrimSpace(userID) == "" {
		if ticket == "" {
			return QRLoginState{}, ErrQRLoginInvalid
		}
		return QRLoginState{}, ErrBadRequest
	}
	ticketHash := HashToken(ticket)
	now := time.Now()
	s.qrMu.Lock()
	s.initQRLocked()
	id, ok := s.qrTickets[ticketHash]
	if !ok {
		s.qrMu.Unlock()
		return QRLoginState{}, ErrQRLoginInvalid
	}
	sess := s.qrSessions[id]
	if sess == nil || sess.ticketHash != ticketHash {
		delete(s.qrTickets, ticketHash)
		s.qrMu.Unlock()
		return QRLoginState{}, ErrQRLoginInvalid
	}
	s.expireQRLocked(sess, now)
	state := sess.snapshotLocked(now)
	switch state.Status {
	case QRLoginExpired:
		s.qrMu.Unlock()
		return state, ErrQRLoginInvalid
	case QRLoginConfirmed, QRLoginConsumed:
		s.qrMu.Unlock()
		return state, ErrQRLoginUsed
	}
	sess.status = QRLoginConfirmed
	sess.userID = userID
	sess.notifyLocked()
	state = sess.snapshotLocked(now)
	s.qrMu.Unlock()
	if s.Enabled() && s.st != nil {
		s.audit(ctx, userID, username, "login_qr", ip, ua, "")
	}
	return state, nil
}

// ClaimQRLogin consumes a confirmed session and returns its bound user id.
// Only the waiting device that holds both ID and Secret can claim it.
func (s *Service) ClaimQRLogin(id, secret string) (string, error) {
	id = strings.TrimSpace(id)
	secret = strings.TrimSpace(secret)
	if s == nil || id == "" || secret == "" {
		return "", ErrQRLoginInvalid
	}
	secretHash := HashToken(secret)
	now := time.Now()
	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	s.initQRLocked()
	sess := s.qrSessions[id]
	if sess == nil || subtle.ConstantTimeCompare([]byte(sess.secretHash), []byte(secretHash)) != 1 {
		return "", ErrQRLoginInvalid
	}
	s.expireQRLocked(sess, now)
	state := sess.snapshotLocked(now)
	switch state.Status {
	case QRLoginExpired:
		return "", ErrQRLoginInvalid
	case QRLoginConsumed:
		return "", ErrQRLoginUsed
	case QRLoginConfirmed:
	default:
		return "", ErrQRLoginNotConfirmed
	}
	sess.status = QRLoginConsumed
	sess.notifyLocked()
	return sess.userID, nil
}

// QRLoginStatus returns the current state for a waiting device.
func (s *Service) QRLoginStatus(id, secret string) (QRLoginState, error) {
	id = strings.TrimSpace(id)
	secret = strings.TrimSpace(secret)
	if s == nil || id == "" || secret == "" {
		return QRLoginState{}, ErrQRLoginInvalid
	}
	secretHash := HashToken(secret)
	now := time.Now()
	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	sess := s.qrSessions[id]
	if sess == nil || subtle.ConstantTimeCompare([]byte(sess.secretHash), []byte(secretHash)) != 1 {
		return QRLoginState{}, ErrQRLoginInvalid
	}
	s.expireQRLocked(sess, now)
	return sess.snapshotLocked(now), nil
}

// WatchQRLogin subscribes to state changes for SSE streaming. The returned
// cancel func must be called when the stream ends.
func (s *Service) WatchQRLogin(id, secret string) (QRLoginState, <-chan struct{}, func(), error) {
	state, err := s.QRLoginStatus(id, secret)
	if err != nil {
		return QRLoginState{}, nil, nil, err
	}
	id = strings.TrimSpace(id)
	s.qrMu.Lock()
	defer s.qrMu.Unlock()
	sess := s.qrSessions[id]
	if sess == nil {
		return QRLoginState{}, nil, nil, ErrQRLoginInvalid
	}
	ch := make(chan struct{}, 1)
	sess.watchers[ch] = struct{}{}
	cancel := func() {
		s.qrMu.Lock()
		defer s.qrMu.Unlock()
		if current := s.qrSessions[id]; current != nil {
			delete(current.watchers, ch)
		}
	}
	return state, ch, cancel, nil
}
