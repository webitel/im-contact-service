package service

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/im-contact-service/internal/domain/events"
	"github.com/webitel/im-contact-service/internal/handler/amqp"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store"
	"github.com/webitel/im-contact-service/internal/store/queries"
)

var (
	_ ContactService           = &contactService{}
	_ amqp.DomainEventsHandler = &contactService{}
)

// EventPublisher defines the contract for publishing domain events.
// Note: We removed the 'topic string' argument because the event knows its own topic.
type EventPublisher interface {
	Publish(ctx context.Context, event events.Event) error
}

type contactService struct {
	logger    *slog.Logger
	store     store.ContactStore
	linkStore store.ContactLinkStore
	publisher EventPublisher
}

// NewContactService creates a new ContactService instance.
func NewContactService(
	store store.ContactStore,
	linkStore store.ContactLinkStore,
	publisher EventPublisher,
	logger *slog.Logger,
) ContactService {
	return &contactService{
		store:     store,
		linkStore: linkStore,
		publisher: publisher,
		logger:    logger.With("component", "contact_service"),
	}
}

// Search retrieves contacts based on the provided filter.
func (s *contactService) Search(ctx context.Context, filter *model.ContactSearchRequest) ([]*model.Contact, error) {
	if filter == nil {
		return nil, errors.InvalidArgument("filter is required", errors.WithID("service.contact.search"))
	}

	return s.store.Search(ctx, filter)
}

// Create persists a new contact and publishes a ContactCreatedEvent.
func (s *contactService) Create(ctx context.Context, input *model.Contact) (*model.Contact, error) {
	if err := s.validateCreate(input); err != nil {
		return nil, err
	}

	s.normalizePhone(input)

	// TODO
	// appClient.ValidateApplicationAccess(ctx, input.ApplicationId, input.IssuerId)

	// TODO
	// issuer + subject uniqueness check ; if exists -> update instead of create

	out, err := s.store.Create(ctx, input)
	if err != nil {
		return nil, err
	}

	event := events.NewContactCreated(out)
	if err := s.publisher.Publish(ctx, event); err != nil {
		return out, err
	}

	return out, nil
}

// Upsert persists a new contact and publishes a ContactCreatedEvent or updates an existing contact and publishes a ContactUpdatedEvent.
func (s *contactService) Upsert(ctx context.Context, contact *model.Contact) (*model.Contact, error) {
	log := s.logger.With("operation", "upsert")
	if err := s.validateCreate(contact); err != nil {
		log.Warn("validating create request", "error", err)

		return nil, err
	}

	s.normalizePhone(contact)

	contact, isInsert, err := s.store.Upsert(ctx, contact)
	if err != nil {
		log.Error("performing upsert query for contact", "error", err)

		return nil, err
	}

	if isInsert {
		event := events.NewContactCreated(contact)
		if err := s.publisher.Publish(ctx, event); err != nil {
			return contact, err
		}
	} else {
		event := events.NewContactUpdated(contact)
		if err := s.publisher.Publish(ctx, event); err != nil {
			return contact, err
		}
	}

	return contact, nil
}

// Update modifies an existing contact and publishes a ContactUpdatedEvent.
func (s *contactService) Update(ctx context.Context, input *model.UpdateContactRequest) (*model.Contact, error) {
	if input == nil || input.ID == uuid.Nil {
		return nil, errors.InvalidArgument("input with a valid ID is required")
	}

	out, err := s.store.Update(ctx, input)
	if err != nil {
		return nil, err
	}

	event := events.NewContactUpdated(out)
	if err := s.publisher.Publish(ctx, event); err != nil {
		return out, err
	}

	return out, nil
}

// Delete removes a contact and publishes a ContactDeletedEvent.
func (s *contactService) Delete(ctx context.Context, input *model.DeleteContactRequest) error {
	if input.ID == uuid.Nil {
		return errors.InvalidArgument("id is required")
	}

	if input.DomainID == 0 {
		return errors.InvalidArgument("domainId is required")
	}

	if err := s.store.Delete(ctx, input); err != nil {
		return err
	}

	// Event handles its own topic and timestamp logic.
	return s.publisher.Publish(ctx, events.NewContactDeleted(input.ID))
}

func (s *contactService) DeleteByDomain(ctx context.Context, domainID int) error {
	err := s.store.ClearByDomain(ctx, domainID)
	if err != nil {
		return err
	}

	return nil
}

func (s *contactService) DeleteBotByFlowID(ctx context.Context, flowID string) error {
	if flowID == "" {
		return errors.InvalidArgument("flow id required to delete bot by flow id")
	}

	err := s.store.DeleteBotByFlowID(ctx, flowID)
	if err != nil {
		return err
	}

	return nil
}

func (s *contactService) PartialUpdate(ctx context.Context, cmd *model.PartialUpdateContactRequest) (*model.Contact, error) {
	if cmd.ID == uuid.Nil || cmd.DomainID <= 0 {
		return nil, errors.InvalidArgument("ID and DomainID are required fields!")
	}

	query := queries.NewContactUpdateQuery().WithDomainIDFilter(cmd.DomainID).WithIDFilter(cmd.ID)

	for _, field := range cmd.Fields {
		switch field {
		case "name":
			query.WithName(cmd.Name)
		case "username":
			query.WithUsername(cmd.Username)
		case "metadata":
			query.WithMetadata(cmd.Metadata)
		case "subject":
			query.WithSubject(cmd.Subject)
		}
	}

	contact, err := s.store.PartialUpdate(ctx, query)
	if err != nil {
		return nil, err
	}

	return contact, nil
}

// validateCreate performs business rules validation for new contacts.
func (s *contactService) validateCreate(input *model.Contact) error {
	if input == nil {
		return errors.InvalidArgument("input is nil")
	}

	if input.Username == "" {
		return errors.InvalidArgument("username is required")
	}

	if input.IssuerID == "" {
		return errors.InvalidArgument("issuerId is required")
	}

	if input.Type == "" {
		return errors.InvalidArgument("contact type is required")
	}

	return nil
}

func (s *contactService) Locate(ctx context.Context, locate *model.LocateContactRequest) (*model.Contact, error) {
	if err := locate.Validate(); err != nil {
		return nil, err
	}

	contact, err := s.store.Locate(ctx, locate)
	if err != nil {
		return nil, err
	}

	return contact, nil
}

// Link records a link of the anonymous (guest) source contact to the
// authenticated target contact and copies the guest data the target lacks.
//
// Idempotent: re-linking the same pair returns the existing link with
// AlreadyLinked set and copies nothing. Linking a source already linked to
// another target fails with codes.AlreadyExists.
func (s *contactService) Link(ctx context.Context, req *model.LinkContactsRequest) (*model.ContactLink, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	log := s.logger.With("operation", "link", "domain_id", req.DomainID, "source_id", req.SourceID, "target_id", req.TargetID)

	var (
		link     *model.ContactLink
		inserted bool
	)

	err := s.linkStore.RunInTx(ctx, func(ctx context.Context, tx store.ContactLinkTx) error {
		source, target, err := s.lockLinkContacts(ctx, tx, req)
		if err != nil {
			return err
		}

		transfer := model.PlanContactLinkTransfer(source, target)

		if inserted, err = tx.InsertLink(ctx, &model.ContactLink{
			SourceID:  req.SourceID,
			TargetID:  req.TargetID,
			DomainID:  req.DomainID,
			AppID:     req.AppID,
			SessionID: req.SessionID,
			DeviceID:  req.DeviceID,
			State:     model.ContactLinkStatePending,
			Copied:    transfer.Audit(),
		}); err != nil {
			return err
		}

		if link, err = tx.GetLinkBySource(ctx, req.DomainID, req.SourceID); err != nil {
			return err
		}

		if !inserted {
			if link.TargetID != req.TargetID {
				return errors.New(
					"source contact is already linked to another contact",
					errors.WithCode(codes.AlreadyExists),
					errors.WithID("service.contact.link"),
				)
			}

			link.AlreadyLinked = true

			return nil
		}

		return tx.ApplyTransfer(ctx, target.ID, transfer)
	})
	if err != nil {
		log.Warn("linking contacts", "error", err)

		return nil, err
	}

	if inserted {
		// The link is committed and a retry would not publish again:
		// a publish failure must not fail the request.
		if err := s.publisher.Publish(ctx, events.NewContactLinked(link)); err != nil {
			log.Error("publishing contact linked event", "error", err)
		}
	}

	return link, nil
}

// lockLinkContacts locks both contacts of the link and checks they may be linked.
func (s *contactService) lockLinkContacts(
	ctx context.Context,
	tx store.ContactLinkTx,
	req *model.LinkContactsRequest,
) (source, target *model.Contact, err error) {
	contacts, err := tx.LockContacts(ctx, []uuid.UUID{req.SourceID, req.TargetID})
	if err != nil {
		return nil, nil, err
	}

	for _, contact := range contacts {
		// A contact of another domain is reported as missing.
		if contact.DomainID != req.DomainID {
			continue
		}

		switch contact.ID {
		case req.SourceID:
			source = contact
		case req.TargetID:
			target = contact
		}
	}

	if source == nil {
		return nil, nil, errors.NotFound("source contact not found", errors.WithID("service.contact.link"))
	}

	if target == nil {
		return nil, nil, errors.NotFound("target contact not found", errors.WithID("service.contact.link"))
	}

	if source.IsBot {
		return nil, nil, errors.New(
			"bot contact can not be linked",
			errors.WithCode(codes.FailedPrecondition),
			errors.WithID("service.contact.link"),
		)
	}

	return source, target, nil
}

// CompleteLink marks the link of the source contact as completed. Idempotent.
func (s *contactService) CompleteLink(ctx context.Context, req *model.CompleteContactLinkRequest) (*model.ContactLink, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	return s.linkStore.Complete(ctx, req)
}

// GetLink returns the link by its source contact, or the newest link by its target contact.
func (s *contactService) GetLink(ctx context.Context, req *model.GetContactLinkRequest) (*model.ContactLink, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	return s.linkStore.Get(ctx, req)
}

// normalizePhone brings the contact phone to E.164. An unparsable phone is
// dropped instead of failing the request: contacts are created on inbound
// messages, which must not be rejected over a malformed optional field.
func (s *contactService) normalizePhone(contact *model.Contact) {
	raw := contact.Phone
	contact.Phone = model.NormalizePhone(raw)

	if raw != "" && contact.Phone == "" {
		s.logger.Warn("dropping invalid contact phone", "issuer", contact.IssuerID)
	}
}
