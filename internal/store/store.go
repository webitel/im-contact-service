package store

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store/queries"
)

type ContactStore interface {
	Search(ctx context.Context, filter *model.ContactSearchRequest) ([]*model.Contact, error)
	Create(ctx context.Context, contact *model.Contact) (*model.Contact, error)
	Update(ctx context.Context, updater *model.UpdateContactRequest) (*model.Contact, error)
	Delete(ctx context.Context, command *model.DeleteContactRequest) error
	ClearByDomain(ctx context.Context, domainID int) error
	Upsert(ctx context.Context, contact *model.Contact) (*model.Contact, bool, error)
	PartialUpdate(ctx context.Context, query queries.Query) (*model.Contact, error)
	DeleteBotByFlowID(ctx context.Context, flowID string) error
	Locate(ctx context.Context, locate *model.LocateContactRequest) (*model.Contact, error)
}

// ContactLinkStore persists links of anonymous (guest) contacts to authenticated contacts.
type ContactLinkStore interface {
	// RunInTx runs fn within a single database transaction:
	// committed when fn returns nil, rolled back otherwise.
	RunInTx(ctx context.Context, fn func(ctx context.Context, tx ContactLinkTx) error) error
	// Complete marks the link of the source as completed (idempotent).
	Complete(ctx context.Context, req *model.CompleteContactLinkRequest) (*model.ContactLink, error)
	// Get returns the link by its source, or the newest link by its target.
	Get(ctx context.Context, req *model.GetContactLinkRequest) (*model.ContactLink, error)
}

// ContactLinkTx is the set of operations available within a contact link transaction.
type ContactLinkTx interface {
	// LockContacts locks (FOR UPDATE, in id order) and returns the contacts
	// with their "via" bindings. Missing ids are absent from the result.
	LockContacts(ctx context.Context, ids []uuid.UUID) ([]*model.Contact, error)
	// InsertLink inserts the link unless its source is already linked;
	// reports whether the row was inserted.
	InsertLink(ctx context.Context, link *model.ContactLink) (bool, error)
	// GetLinkBySource returns the link of the source contact.
	GetLinkBySource(ctx context.Context, domainID int, sourceID uuid.UUID) (*model.ContactLink, error)
	// ApplyTransfer copies the guest data to the target contact without
	// overwriting any of the target's values.
	ApplyTransfer(ctx context.Context, targetID uuid.UUID, transfer *model.ContactLinkTransfer) error
}

type SettingsStore interface {
	Get(ctx context.Context, contactID uuid.UUID) (*model.ContactSettings, error)
	Update(ctx context.Context, command *model.UpdateContactSettingsRequest) (*model.ContactSettings, error)
	Create(ctx context.Context, command *model.CreateContactSettingsRequest) (*model.ContactSettings, error)
}

type ViaStore interface {
	Create(ctx context.Context, communication *model.CreateViaCommunicationCommand) (*model.ViaCommunication, error)
	Update(ctx context.Context, communication *model.ViaCommunication) (*model.ViaCommunication, error)
	PartialUpdate(ctx context.Context, updateCommand *model.CommunicationViaPartialUpdateCmd) (*model.ViaCommunication, error)
	Search(ctx context.Context, filter *model.SearchViaCommunicationsFilter) ([]*model.ViaCommunication, error)
}
