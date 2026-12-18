package backend

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"

	librespot "github.com/devgianlu/go-librespot"
)

const loginLinkPrefix = "to complete authentication visit the following link: "

// slogLogger adapts log/slog to librespot.Logger. It also watches for the
// interactive OAuth message so the UI can show the login link.
type slogLogger struct {
	l       *slog.Logger
	onLogin func(url string)
	// shared across WithField/WithError copies
	loginOnce *sync.Once
}

func newLogger(l *slog.Logger, onLogin func(url string)) *slogLogger {
	return &slogLogger{l: l, onLogin: onLogin, loginOnce: &sync.Once{}}
}

func (s *slogLogger) capture(msg string) {
	if s.onLogin == nil {
		return
	}
	if i := strings.Index(msg, loginLinkPrefix); i >= 0 {
		url := strings.TrimSpace(msg[i+len(loginLinkPrefix):])
		s.loginOnce.Do(func() { s.onLogin(url) })
	}
}

func (s *slogLogger) Tracef(f string, a ...interface{}) { s.l.Debug(fmt.Sprintf(f, a...)) }
func (s *slogLogger) Debugf(f string, a ...interface{}) { s.l.Debug(fmt.Sprintf(f, a...)) }
func (s *slogLogger) Infof(f string, a ...interface{}) {
	m := fmt.Sprintf(f, a...)
	s.capture(m)
	s.l.Info(m)
}
func (s *slogLogger) Warnf(f string, a ...interface{})  { s.l.Warn(fmt.Sprintf(f, a...)) }
func (s *slogLogger) Errorf(f string, a ...interface{}) { s.l.Error(fmt.Sprintf(f, a...)) }

func (s *slogLogger) Trace(a ...interface{}) { s.l.Debug(fmt.Sprint(a...)) }
func (s *slogLogger) Debug(a ...interface{}) { s.l.Debug(fmt.Sprint(a...)) }
func (s *slogLogger) Info(a ...interface{}) {
	m := fmt.Sprint(a...)
	s.capture(m)
	s.l.Info(m)
}
func (s *slogLogger) Warn(a ...interface{})  { s.l.Warn(fmt.Sprint(a...)) }
func (s *slogLogger) Error(a ...interface{}) { s.l.Error(fmt.Sprint(a...)) }

func (s *slogLogger) WithField(k string, v interface{}) librespot.Logger {
	return &slogLogger{l: s.l.With(k, v), onLogin: s.onLogin, loginOnce: s.loginOnce}
}

func (s *slogLogger) WithError(err error) librespot.Logger {
	return &slogLogger{l: s.l.With("error", err), onLogin: s.onLogin, loginOnce: s.loginOnce}
}
