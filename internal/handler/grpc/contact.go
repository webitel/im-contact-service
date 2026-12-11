package grpc

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	impb "github.com/webitel/im-contact-service/gen/go/contact/v1"
	"github.com/webitel/im-contact-service/internal/handler/grpc/mapper"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/service"
	"github.com/webitel/im-contact-service/internal/utils"
)

var _ impb.ContactsServer = &ContactServer{}

type ContactServer struct {
	impb.UnimplementedContactsServer

	logger  *slog.Logger
	handler service.ContactService
}

func NewContactService(handler service.ContactService, logger *slog.Logger) *ContactServer {
	return &ContactServer{handler: handler, logger: logger}
}

func (c *ContactServer) SearchContact(ctx context.Context, request *impb.SearchContactRequest) (*impb.ContactList, error) {
	ids := utils.Map(request.GetIds(), func(id string) uuid.UUID {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return uuid.Nil
		}

		return parsed
	})
	page, size := ParsePagination(request.GetPage(), request.GetSize())
	domainID := int(request.GetDomainId())

	contacts, err := c.handler.Search(ctx, &model.ContactSearchRequest{
		Page:     page,
		Size:     size, // + 1,
		Q:        &request.Q,
		Sort:     request.GetSort(),
		Fields:   request.GetFields(),
		Apps:     request.GetAppId(),
		Issuers:  request.GetIssId(),
		Types:    request.GetType(),
		Subjects: request.GetSubjects(),
		DomainID: &domainID,
		IDs:      ids,
		OnlyBots: request.OnlyBots,
		Via:      request.GetVia(),
	})
	if err != nil {
		return nil, err
	}

	result := &impb.ContactList{
		Page:     page,
		Size:     size,
		Contacts: make([]*impb.Contact, 0, len(contacts)),
	}

	result.Contacts = utils.Map(contacts, func(contact *model.Contact) *impb.Contact {
		marshaledContact := mapper.MarshalContact(contact)

		return marshaledContact
	})
	result.Contacts, result.Next = ResolvePaging(int(size), result.GetContacts())

	return result, nil
}

func (c *ContactServer) CreateContact(ctx context.Context, request *impb.CreateContactRequest) (*impb.Contact, error) {
	timeNow := time.Now()

	contact, err := c.handler.Create(ctx, &model.Contact{
		BaseModel: model.BaseModel{
			CreatedAt: timeNow,
			UpdatedAt: timeNow,
			DomainID:  int(request.GetDomainId()),
		},
		IssuerID:        request.GetIssId(),
		ApplicationID:   request.GetAppId(),
		Type:            request.GetType(),
		Name:            request.GetName(),
		ChatDisplayName: request.GetChatDisplayName(),
		Username:        request.GetUsername(),
		Metadata:        request.GetMetadata(),
		SubjectID:       request.GetSubject(),
		IsBot:           request.GetIsBot(),
		Phone:           request.GetPhone(),
	})
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContact(contact), nil
}

func (c *ContactServer) UpdateContact(ctx context.Context, request *impb.UpdateContactRequest) (*impb.Contact, error) {
	contactID, err := uuid.Parse(request.GetId())
	if err != nil {
		return nil, errors.New("invalid contact id", errors.WithCause(err))
	}

	updatedContact, err := c.handler.Update(ctx, &model.UpdateContactRequest{
		ID:       contactID,
		Name:     &request.Name,
		Username: &request.Username,
		Metadata: request.GetMetadata(),
		Subject:  request.GetSubject(),
		DomainID: int(request.GetDomainId()),
	})
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContact(updatedContact), nil
}

func (c *ContactServer) DeleteContact(ctx context.Context, request *impb.DeleteContactRequest) (*impb.Contact, error) {
	contactID, err := uuid.Parse(request.GetId())
	if err != nil {
		return nil, errors.New("invalid contact id", errors.WithCause(err))
	}

	err = c.handler.Delete(ctx, &model.DeleteContactRequest{
		ID:       contactID,
		DomainID: int(request.GetDomainId()),
	})

	return nil, err
}

func (c *ContactServer) Upsert(ctx context.Context, req *impb.CreateContactRequest) (*impb.Contact, error) {
	var (
		contact = &model.Contact{
			BaseModel: model.BaseModel{
				DomainID: int(req.GetDomainId()),
			},
			IssuerID:        req.GetIssId(),
			ApplicationID:   req.GetAppId(),
			Type:            req.GetType(),
			Name:            req.GetName(),
			ChatDisplayName: req.GetChatDisplayName(),
			Username:        req.GetUsername(),
			Metadata:        req.GetMetadata(),
			SubjectID:       req.GetSubject(),
			Phone:           req.GetPhone(),
		}
		err error
	)

	if contact, err = c.handler.Upsert(ctx, contact); err != nil {
		return nil, err
	}

	return mapper.MarshalContact(contact), nil
}

func (c *ContactServer) Patch(ctx context.Context, request *impb.PatchContactRequest) (*impb.Contact, error) {
	contactPartialUpdateCmd := mapper.MapPatchContactRequestToPartialUpdateContactCommand(request)

	contact, err := c.handler.PartialUpdate(ctx, contactPartialUpdateCmd)
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContact(contact), nil
}

func (c *ContactServer) Locate(ctx context.Context, request *impb.LocateContactRequest) (*impb.LocateContactResponse, error) {
	var id uuid.UUID
	if err := utils.ParseStringToUUID(request.GetId(), &id); err != nil {
		return nil, err
	}

	locateQuery := model.LocateContactRequest{
		ID: id,
		DC: int(request.GetDomainId()),
	}

	contact, err := c.handler.Locate(ctx, &locateQuery)
	if err != nil {
		return nil, err
	}

	pbContact := mapper.MarshalContact(contact)

	return &impb.LocateContactResponse{
		Item: pbContact,
	}, nil
}

func (c *ContactServer) LinkContacts(ctx context.Context, request *impb.LinkContactsRequest) (*impb.ContactLink, error) {
	var sourceID, targetID uuid.UUID
	if err := utils.ParseStringToUUID(request.GetSourceId(), &sourceID); err != nil {
		return nil, err
	}

	if err := utils.ParseStringToUUID(request.GetTargetId(), &targetID); err != nil {
		return nil, err
	}

	link, err := c.handler.Link(ctx, &model.LinkContactsRequest{
		DomainID:  int(request.GetDomainId()),
		SourceID:  sourceID,
		TargetID:  targetID,
		AppID:     request.GetAppId(),
		SessionID: request.GetSessionId(),
		DeviceID:  request.GetDeviceId(),
	})
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContactLink(link), nil
}

func (c *ContactServer) CompleteContactLink(ctx context.Context, request *impb.CompleteContactLinkRequest) (*impb.ContactLink, error) {
	var sourceID uuid.UUID
	if err := utils.ParseStringToUUID(request.GetSourceId(), &sourceID); err != nil {
		return nil, err
	}

	link, err := c.handler.CompleteLink(ctx, &model.CompleteContactLinkRequest{
		DomainID: int(request.GetDomainId()),
		SourceID: sourceID,
	})
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContactLink(link), nil
}

func (c *ContactServer) GetContactLink(ctx context.Context, request *impb.GetContactLinkRequest) (*impb.ContactLink, error) {
	req := &model.GetContactLinkRequest{DomainID: int(request.GetDomainId())}

	switch key := request.GetKey().(type) {
	case *impb.GetContactLinkRequest_SourceId:
		if err := utils.ParseStringToUUID(key.SourceId, &req.SourceID); err != nil {
			return nil, err
		}
	case *impb.GetContactLinkRequest_TargetId:
		if err := utils.ParseStringToUUID(key.TargetId, &req.TargetID); err != nil {
			return nil, err
		}
	default:
		return nil, errors.InvalidArgument("source_id or target_id is required", errors.WithID("grpc.contact.get_contact_link"))
	}

	link, err := c.handler.GetLink(ctx, req)
	if err != nil {
		return nil, err
	}

	return mapper.MarshalContactLink(link), nil
}
