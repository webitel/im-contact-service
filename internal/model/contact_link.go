package model

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

// ContactLinkState is the lifecycle state of a ContactLink.
type ContactLinkState int16

const (
	ContactLinkStateUnspecified ContactLinkState = 0
	// ContactLinkStatePending means the link is recorded but the hand-over
	// (threads, sessions) is not completed yet.
	ContactLinkStatePending ContactLinkState = 1
	// ContactLinkStateCompleted means the hand-over is done.
	ContactLinkStateCompleted ContactLinkState = 2
)

// GuestMetadataPrefix prefixes the guest (source) metadata keys copied to the
// target contact on link. Contact upsert keeps the keys with this prefix.
const GuestMetadataPrefix = "guest."

// ContactLink links an anonymous (guest) contact (source) to an authenticated
// contact (target). A source is linked at most once.
type ContactLink struct {
	SourceID    uuid.UUID        `db:"source_id" json:"source_id"`
	TargetID    uuid.UUID        `db:"target_id" json:"target_id"`
	DomainID    int              `db:"domain_id" json:"domain_id"`
	AppID       string           `db:"app_id" json:"app_id"`
	SessionID   string           `db:"session_id" json:"session_id"`
	DeviceID    string           `db:"device_id" json:"device_id"`
	State       ContactLinkState `db:"state" json:"state"`
	Copied      map[string]any   `db:"copied" json:"copied"`
	CreatedAt   time.Time        `db:"created_at" json:"created_at"`
	CompletedAt *time.Time       `db:"completed_at" json:"completed_at"`

	// AlreadyLinked is true when the link existed before the request.
	AlreadyLinked bool `db:"-" json:"already_linked"`
}

func (l *ContactLink) CreatedAtUnixMilli() int64 {
	if l == nil || l.CreatedAt.IsZero() {
		return 0
	}

	return l.CreatedAt.UnixMilli()
}

func (l *ContactLink) CompletedAtUnixMilli() int64 {
	if l == nil || l.CompletedAt == nil || l.CompletedAt.IsZero() {
		return 0
	}

	return l.CompletedAt.UnixMilli()
}

// LinkContactsRequest records a link of the source contact to the target contact.
type LinkContactsRequest struct {
	DomainID  int
	SourceID  uuid.UUID
	TargetID  uuid.UUID
	AppID     string
	SessionID string
	DeviceID  string
}

func (r *LinkContactsRequest) Validate() error {
	if r == nil {
		return errors.InvalidArgument("link contacts request is required", errors.WithID("model.contact_link.validate"))
	}

	if r.DomainID <= 0 {
		return errors.InvalidArgument("domain id is required", errors.WithID("model.contact_link.validate"))
	}

	if r.SourceID == uuid.Nil || r.TargetID == uuid.Nil {
		return errors.InvalidArgument("source and target contact ids are required", errors.WithID("model.contact_link.validate"))
	}

	if r.SourceID == r.TargetID {
		return errors.InvalidArgument("source and target contacts must differ", errors.WithID("model.contact_link.validate"))
	}

	return nil
}

// CompleteContactLinkRequest marks a pending link of the source contact as completed.
type CompleteContactLinkRequest struct {
	DomainID int
	SourceID uuid.UUID
}

func (r *CompleteContactLinkRequest) Validate() error {
	if r == nil || r.DomainID <= 0 || r.SourceID == uuid.Nil {
		return errors.InvalidArgument("domain id and source contact id are required", errors.WithID("model.contact_link.validate"))
	}

	return nil
}

// GetContactLinkRequest locates a link by its source or (the newest one) by its target.
type GetContactLinkRequest struct {
	DomainID int
	SourceID uuid.UUID
	TargetID uuid.UUID
}

func (r *GetContactLinkRequest) Validate() error {
	if r == nil || r.DomainID <= 0 {
		return errors.InvalidArgument("domain id is required", errors.WithID("model.contact_link.validate"))
	}

	if (r.SourceID == uuid.Nil) == (r.TargetID == uuid.Nil) {
		return errors.InvalidArgument("exactly one of source or target contact id is required", errors.WithID("model.contact_link.validate"))
	}

	return nil
}

// ContactLinkTransfer is the guest data copied to the target contact on link.
// Target values always win: the guest only fills the gaps.
type ContactLinkTransfer struct {
	// Phone is set when the target has no phone and the guest has one.
	Phone string
	// Metadata holds guest metadata keys (prefixed with GuestMetadataPrefix)
	// the target lacks.
	Metadata map[string]string
	// Via holds guest "via" bindings the target lacks.
	Via []*ViaCommunication
}

// PlanContactLinkTransfer computes what is copied from the guest (source)
// to the target contact. Name, username, type, issuer, subject, application,
// chat display name and the bot flag are never copied.
func PlanContactLinkTransfer(source, target *Contact) *ContactLinkTransfer {
	transfer := &ContactLinkTransfer{}

	if target.Phone == "" && source.Phone != "" {
		transfer.Phone = source.Phone
	}

	for key, value := range source.Metadata {
		guestKey := GuestMetadataKey(key)

		if _, exists := target.Metadata[guestKey]; exists {
			continue
		}

		if transfer.Metadata == nil {
			transfer.Metadata = make(map[string]string)
		}

		transfer.Metadata[guestKey] = value
	}

	for _, via := range source.Via {
		if via == nil {
			continue
		}

		if slices.ContainsFunc(target.Via, func(v *ViaCommunication) bool { return v != nil && v.Via == via.Via }) {
			continue
		}

		copied := *via
		copied.ContactID = target.ID
		transfer.Via = append(transfer.Via, &copied)
	}

	slices.SortFunc(transfer.Via, func(a, b *ViaCommunication) int { return strings.Compare(a.Via, b.Via) })

	return transfer
}

// GuestMetadataKey returns the target metadata key of a guest metadata key:
// "k" and ".k" (OIDC claims are stored with a leading dot) become "guest.k";
// a key already prefixed with "guest." is kept.
func GuestMetadataKey(key string) string {
	if strings.HasPrefix(key, GuestMetadataPrefix) {
		return key
	}

	return GuestMetadataPrefix + strings.TrimPrefix(key, ".")
}

// IsEmpty reports whether nothing is copied.
func (t *ContactLinkTransfer) IsEmpty() bool {
	return t == nil || (t.Phone == "" && len(t.Metadata) == 0 && len(t.Via) == 0)
}

// Audit returns the JSON-friendly record of the copied attributes,
// stored as contact_link.copied.
func (t *ContactLinkTransfer) Audit() map[string]any {
	audit := make(map[string]any)
	if t == nil {
		return audit
	}

	if t.Phone != "" {
		audit["phone"] = t.Phone
	}

	if len(t.Metadata) > 0 {
		md := make(map[string]any, len(t.Metadata))
		for _, key := range slices.Sorted(maps.Keys(t.Metadata)) {
			md[key] = t.Metadata[key]
		}

		audit["metadata"] = md
	}

	if len(t.Via) > 0 {
		via := make([]any, 0, len(t.Via))
		for _, v := range t.Via {
			via = append(via, v.Via)
		}

		audit["via"] = via
	}

	return audit
}
