package events

import (
	"time"

	"github.com/google/uuid"

	"github.com/webitel/im-contact-service/internal/model"
)

const (
	ContactCreatedTopic = "contact.created"
	ContactUpdatedTopic = "contact.updated"
	ContactDeletedTopic = "contact.deleted"
	ContactLinkedTopic  = "contact.linked"
)

type ContactCreated struct {
	Base

	ContactID     uuid.UUID `json:"contact_id"`
	Name          string    `json:"name"`
	Username      string    `json:"username"`
	Type          string    `json:"type"`
	ApplicationID string    `json:"application_id"`
	IssuerID      string    `json:"issuer_id"`
}

var _ Event = (*ContactCreated)(nil)

func NewContactCreated(m *model.Contact) *ContactCreated {
	return &ContactCreated{
		Base: Base{
			ID:        m.ID,
			TopicName: ContactCreatedTopic,
			Timestamp: m.CreatedAt,
		},
		ContactID:     m.ID,
		Name:          m.Name,
		Username:      m.Username,
		Type:          m.Type,
		ApplicationID: m.ApplicationID,
		IssuerID:      m.IssuerID,
	}
}

type ContactUpdated struct {
	Base

	ContactID uuid.UUID `json:"contact_id"`
	Name      string    `json:"name"`
	Username  string    `json:"username"`
	Type      string    `json:"type"`
}

var _ Event = (*ContactUpdated)(nil)

func NewContactUpdated(m *model.Contact) *ContactUpdated {
	return &ContactUpdated{
		Base: Base{
			ID:        m.ID,
			TopicName: ContactUpdatedTopic,
			Timestamp: m.UpdatedAt,
		},
		ContactID: m.ID,
		Name:      m.Name,
		Username:  m.Username,
		Type:      m.Type,
	}
}

type ContactDeleted struct {
	Base

	ContactID uuid.UUID `json:"contact_id"`
}

var _ Event = (*ContactDeleted)(nil)

func NewContactDeleted(id uuid.UUID) *ContactDeleted {
	return &ContactDeleted{
		Base: Base{
			ID:        id,
			TopicName: ContactDeletedTopic,
			Timestamp: time.Now().UTC(),
		},
		ContactID: id,
	}
}

// ContactLinked is published when an anonymous (guest) contact (source)
// is linked to an authenticated contact (target).
type ContactLinked struct {
	Base

	DomainID int       `json:"domain_id"`
	SourceID uuid.UUID `json:"source_id"`
	TargetID uuid.UUID `json:"target_id"`
	AppID    string    `json:"app_id"`
}

var _ Event = (*ContactLinked)(nil)

func NewContactLinked(link *model.ContactLink) *ContactLinked {
	occurredAt := link.CreatedAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}

	return &ContactLinked{
		Base: Base{
			ID:        link.SourceID,
			TopicName: ContactLinkedTopic,
			Timestamp: occurredAt,
		},
		DomainID: link.DomainID,
		SourceID: link.SourceID,
		TargetID: link.TargetID,
		AppID:    link.AppID,
	}
}
