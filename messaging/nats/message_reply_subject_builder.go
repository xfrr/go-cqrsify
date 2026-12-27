package messagingnats

import (
	"fmt"
	"time"

	"github.com/xfrr/go-cqrsify/messaging"
)

var _ SubjectBuilder = (*MessageTypeReplySubjectBuilder)(nil)

// defaultReplySubjectBuilder is the default subject builder for reply messages.
var defaultReplySubjectBuilder = NewMessageTypeReplySubjectBuilder()

// MessageTypeReplySubjectBuilder builds a unique NATS reply subject from a message's type and ID/timestamp.
type MessageTypeReplySubjectBuilder struct{}

func NewMessageTypeReplySubjectBuilder() *MessageTypeReplySubjectBuilder {
	return &MessageTypeReplySubjectBuilder{}
}

// Build builds a NATS reply subject based on the message type and identifier.
func (b *MessageTypeReplySubjectBuilder) Build(m messaging.Message) string {
	baseSubject := m.MessageType() + ".reply"
	switch {
	case m.MessageID() != "":
		return baseSubject + "." + m.MessageID()
	case !m.MessageTimestamp().IsZero():
		return fmt.Sprintf("%s.%d", baseSubject, m.MessageTimestamp().UnixNano())
	default:
		return fmt.Sprintf("%s.%d", baseSubject, time.Now().UnixNano())
	}
}
