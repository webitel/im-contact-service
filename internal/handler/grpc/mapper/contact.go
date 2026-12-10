package mapper

import (
	"math"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/structpb"

	impb "github.com/webitel/im-contact-service/gen/go/contact/v1"
	"github.com/webitel/im-contact-service/internal/model"
)

//go:generate goverter gen github.com/webitel/im-contact-service/internal/handler/grpc/mapper

// goverter:converter
// goverter:matchIgnoreCase
// goverter:extend ConvertInt32ToInt
// goverter:extend github.com/google/uuid:Parse
type ContactInConverter interface {
	ConvertUpdateRequest(*impb.UpdateContactRequest) (*model.UpdateContactRequest, error)
	// goverter:map FieldMask.Paths Fields
	// goverter:useZeroValueOnPointerInconsistency
	ConvertPartialUpdateRequest(*impb.PatchContactRequest) (*model.PartialUpdateContactRequest, error)
	ConvertDeleteRequest(*impb.DeleteContactRequest) (*model.DeleteContactRequest, error)
}

func MarshalViaList(vias []*model.ViaCommunication) []*impb.Via {
	items := make([]*impb.Via, len(vias))
	for i, via := range vias {
		md, err := structpb.NewStruct(via.Metadata)
		if err != nil {
			continue
		}

		items[i] = &impb.Via{
			ContactId:     via.ContactID.String(),
			Via:           via.Via,
			Disable:       via.Disable,
			DisableReason: via.DisableReason,
			CreatedAt:     via.CreatedAtUTCUnix(),
			UpdatedAt:     via.UpdatedAtUTCUnix(),
			Metadata:      md,
		}
	}

	return items
}

func MarshalContact(contact *model.Contact) *impb.Contact {
	if contact == nil {
		return nil
	}

	return &impb.Contact{
		Id:              contact.ID.String(),
		IssId:           contact.IssuerID,
		AppId:           contact.ApplicationID,
		Type:            contact.Type,
		Name:            contact.Name,
		ChatDisplayName: contact.ChatDisplayName,
		Username:        contact.Username,
		Metadata:        contact.Metadata,
		CreatedAt:       contact.CreatedAt.UnixMilli(),
		UpdatedAt:       contact.UpdatedAt.UnixMilli(),
		Subject:         contact.SubjectID,
		DomainId:        domainIDToProto(contact.DomainID),
		IsBot:           contact.IsBot,
		Vias:            MarshalViaList(contact.Via),
		Phone:           contact.Phone,
	}
}

// domainIDToProto narrows a domain ID to the int32 proto field. Domain IDs
// enter the service as int32 (request domain_id), so an out-of-range value is
// a bug; it maps to 0 instead of silently wrapping to another domain's ID.
func domainIDToProto(id int) int32 {
	if id < math.MinInt32 || id > math.MaxInt32 {
		return 0
	}

	return int32(id)
}

func MapPatchContactRequestToPartialUpdateContactCommand(request *impb.PatchContactRequest) *model.PartialUpdateContactRequest {
	id, _ := uuid.Parse(request.GetId())

	return &model.PartialUpdateContactRequest{
		ID:       id,
		DomainID: int(request.GetDomainId()),
		Name:     request.GetName(),
		Username: request.GetUsername(),
		Metadata: request.GetMetadata(),
		Subject:  request.GetSubject(),
		Fields:   request.GetFieldMask().GetPaths(),
	}
}

// MarshalContactLink maps a contact link to its gRPC representation.
func MarshalContactLink(link *model.ContactLink) *impb.ContactLink {
	if link == nil {
		return nil
	}

	copied, err := structpb.NewStruct(link.Copied)
	if err != nil {
		copied = nil
	}

	return &impb.ContactLink{
		SourceId:      link.SourceID.String(),
		TargetId:      link.TargetID.String(),
		State:         impb.ContactLinkState(link.State),
		Copied:        copied,
		CreatedAt:     link.CreatedAtUnixMilli(),
		CompletedAt:   link.CompletedAtUnixMilli(),
		AlreadyLinked: link.AlreadyLinked,
	}
}
