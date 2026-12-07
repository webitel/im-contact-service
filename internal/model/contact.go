package model

import (
	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

type Contact struct {
	BaseModel `json:"base_model"`

	IssuerID      string `json:"issuer_id" db:"issuer_id"`
	SubjectID     string `json:"subject_id" db:"subject_id"`
	ApplicationID string `json:"application_id" db:"application_id"`
	Type          string `json:"type" db:"type"`

	Name string `json:"name" db:"name"`
	// ChatDisplayName is the chat display name shown to external contacts
	// (wbt_user.chat_name for Webitel operators); empty when unset.
	ChatDisplayName string            `json:"chat_display_name" db:"chat_display_name"`
	Username        string            `json:"username" db:"username"`
	Metadata        map[string]string `json:"metadata" db:"metadata"`
	IsBot           bool              `jsob:"is_bot" db:"is_bot" json:"is_bot"`
	// Phone is the contact's phone number in E.164 format; empty if unknown.
	Phone string `json:"phone" db:"phone"`

	Via []*ViaCommunication `json:"via" db:"via"`
}

func (c *Contact) TableName() string { return "im_contact.contact" }

func (c *Contact) Equal(compare *Contact) bool {
	if c == nil && compare == nil {
		return true
	}

	return c.ApplicationID == compare.ApplicationID &&
		c.ID == compare.ID &&
		c.DomainID == compare.DomainID &&
		c.IssuerID == compare.IssuerID &&
		c.Name == compare.Name &&
		c.ChatDisplayName == compare.ChatDisplayName &&
		c.Type == compare.Type &&
		c.Username == compare.Username &&
		c.IsBot == compare.IsBot &&
		c.Phone == compare.Phone
}

func ContactAllowedFields() []string {
	return []string{
		"issuer_id", "application_id", "type", "name", "username", "metadata",
		"id", "domain_id", "created_at", "updated_at", "subject_id", "is_bot", "via", "phone",
		"chat_display_name",
	}
}

func ContactDefaultSort() string { return "-created_at" }

func (c *Contact) DefaultFields() []string {
	return []string{
		"issuer_id", "application_id", "type", "name", "username", "metadata",
		"id", "domain_id", "created_at", "updated_at", "subject_id", "is_bot", "phone",
		"chat_display_name",
	}
}

type ContactSearchRequest struct {
	DomainID *int        `json:"domain_id"`
	IDs      []uuid.UUID `json:"ids"`
	Page     int32       `json:"page"`
	Size     int32       `json:"size"`
	Q        *string     `json:"q"`
	Sort     string      `json:"sort"`
	Fields   []string    `json:"fields"`
	Apps     []string    `json:"apps"`
	Issuers  []string    `json:"issuers"`
	Types    []string    `json:"types"`
	Subjects []string    `json:"subjects"`
	OnlyBots *bool       `json:"is_bot"`
	Via      string
}

type UpdateContactRequest struct {
	ID       uuid.UUID         `json:"id"`
	DomainID int               `json:"domain_id"`
	Name     *string           `json:"name"`
	Username *string           `json:"username"`
	Metadata map[string]string `json:"metadata"`
	Subject  string            `json:"subject"`
}

type PartialUpdateContactRequest struct {
	ID       uuid.UUID         `json:"id"`
	DomainID int               `json:"domain_id"`
	Name     string            `json:"name"`
	Username string            `json:"username"`
	Metadata map[string]string `json:"md"`
	Subject  string            `json:"sub"`
	Fields   []string
}

type CanSendRequest struct {
	From uuid.UUID `json:"from"`
	To   uuid.UUID `json:"to"`
}

type CanInviteRequest struct {
	From uuid.UUID
	To   uuid.UUID
}

type DeleteContactRequest struct {
	DomainID int       `json:"domain_id"`
	ID       uuid.UUID `json:"id"`
}

type CreateContactRequest struct {
	IssuerID      uuid.UUID         `json:"issuer_id"`
	SubjectID     string            `json:"subject_id"`
	ApplicationID uuid.UUID         `json:"application_id"`
	Type          string            `json:"type"`
	Name          string            `json:"name"`
	Username      string            `json:"username"`
	Metadata      map[string]string `json:"metadata"`
}

type LocateContactRequest struct {
	ID uuid.UUID
	DC int
}

func (l *LocateContactRequest) Validate() error {
	if l == nil {
		return errors.InvalidArgument("received nil pointer call for locate contact request", errors.WithID("model.contact.validate"))
	}

	if l.DC <= 0 {
		return errors.InvalidArgument("domain id is required", errors.WithID("model.contact.validate"))
	}

	if l.ID == uuid.Nil {
		return errors.InvalidArgument("contact id is required", errors.WithID("model.contact.validate"))
	}

	return nil
}
