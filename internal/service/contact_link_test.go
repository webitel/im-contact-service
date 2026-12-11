package service

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/im-contact-service/internal/domain/events"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store"
)

// fakeLinkStore is an in-memory store.ContactLinkStore emulating the SQL
// semantics of the postgres store (ON CONFLICT DO NOTHING, target values win).
// A transaction works on a copy committed only when fn succeeds.
type fakeLinkStore struct {
	contacts map[uuid.UUID]*model.Contact
	links    map[uuid.UUID]*model.ContactLink
}

func newFakeLinkStore(contacts ...*model.Contact) *fakeLinkStore {
	s := &fakeLinkStore{
		contacts: make(map[uuid.UUID]*model.Contact),
		links:    make(map[uuid.UUID]*model.ContactLink),
	}
	for _, c := range contacts {
		s.contacts[c.ID] = c
	}

	return s
}

func cloneContact(c *model.Contact) *model.Contact {
	out := *c
	out.Metadata = maps.Clone(c.Metadata)
	out.Via = nil

	for _, v := range c.Via {
		vc := *v
		out.Via = append(out.Via, &vc)
	}

	return &out
}

func (s *fakeLinkStore) clone() *fakeLinkStore {
	out := newFakeLinkStore()
	for id, c := range s.contacts {
		out.contacts[id] = cloneContact(c)
	}

	for id, l := range s.links {
		lc := *l
		out.links[id] = &lc
	}

	return out
}

func (s *fakeLinkStore) RunInTx(ctx context.Context, fn func(ctx context.Context, tx store.ContactLinkTx) error) error {
	tx := s.clone()
	if err := fn(ctx, tx); err != nil {
		return err
	}

	s.contacts, s.links = tx.contacts, tx.links

	return nil
}

func (s *fakeLinkStore) Complete(_ context.Context, req *model.CompleteContactLinkRequest) (*model.ContactLink, error) {
	l, ok := s.links[req.SourceID]
	if !ok || l.DomainID != req.DomainID {
		return nil, errors.NotFound("contact link not found")
	}

	l.State = model.ContactLinkStateCompleted
	if l.CompletedAt == nil {
		now := time.Now()
		l.CompletedAt = &now
	}

	out := *l

	return &out, nil
}

func (s *fakeLinkStore) Get(_ context.Context, req *model.GetContactLinkRequest) (*model.ContactLink, error) {
	var found *model.ContactLink

	for _, l := range s.links {
		if l.DomainID != req.DomainID {
			continue
		}

		if req.SourceID != uuid.Nil && l.SourceID == req.SourceID {
			found = l
		}

		if req.TargetID != uuid.Nil && l.TargetID == req.TargetID && (found == nil || linkBefore(l, found)) {
			found = l
		}
	}

	if found == nil {
		return nil, errors.NotFound("contact link not found")
	}

	out := *found

	return &out, nil
}

// linkBefore mirrors the store's by-target order: pending first, then newest.
func linkBefore(a, b *model.ContactLink) bool {
	if a.State != b.State {
		return a.State < b.State
	}

	return a.CreatedAt.After(b.CreatedAt)
}

func (s *fakeLinkStore) LockContacts(_ context.Context, ids []uuid.UUID) ([]*model.Contact, error) {
	var out []*model.Contact

	for _, id := range ids {
		if c, ok := s.contacts[id]; ok {
			out = append(out, cloneContact(c))
		}
	}

	return out, nil
}

func (s *fakeLinkStore) InsertLink(_ context.Context, link *model.ContactLink) (bool, error) {
	if _, ok := s.links[link.SourceID]; ok {
		return false, nil
	}

	l := *link
	l.CreatedAt = time.Now()
	s.links[link.SourceID] = &l

	return true, nil
}

func (s *fakeLinkStore) GetLinkBySource(_ context.Context, domainID int, sourceID uuid.UUID) (*model.ContactLink, error) {
	l, ok := s.links[sourceID]
	if !ok || l.DomainID != domainID {
		return nil, errors.NotFound("contact link not found")
	}

	out := *l

	return &out, nil
}

func (s *fakeLinkStore) ApplyTransfer(_ context.Context, targetID uuid.UUID, transfer *model.ContactLinkTransfer) error {
	target := s.contacts[targetID]

	if target.Phone == "" {
		target.Phone = transfer.Phone
	}

	for k, v := range transfer.Metadata {
		if target.Metadata == nil {
			target.Metadata = map[string]string{}
		}

		if _, ok := target.Metadata[k]; !ok {
			target.Metadata[k] = v
		}
	}

	for _, via := range transfer.Via {
		exists := false

		for _, v := range target.Via {
			exists = exists || v.Via == via.Via
		}

		if !exists {
			vc := *via
			vc.ContactID = targetID
			target.Via = append(target.Via, &vc)
		}
	}

	return nil
}

type recordingPublisher struct {
	events []events.Event
}

func (p *recordingPublisher) Publish(_ context.Context, event events.Event) error {
	p.events = append(p.events, event)

	return nil
}

const testDomain = 1

func newGuest(md map[string]string, phone string, via ...string) *model.Contact {
	c := &model.Contact{
		BaseModel: model.BaseModel{ID: uuid.New(), DomainID: testDomain},
		IssuerID:  "im:app", SubjectID: uuid.NewString(), Type: "portal", Username: "guest",
		Metadata: md, Phone: phone,
	}
	for _, v := range via {
		c.Via = append(c.Via, &model.ViaCommunication{ContactID: c.ID, Via: v})
	}

	return c
}

func newLinkService(t *testing.T, contacts ...*model.Contact) (*contactService, *fakeLinkStore, *recordingPublisher) {
	t.Helper()

	linkStore := newFakeLinkStore(contacts...)
	pub := &recordingPublisher{}
	svc := NewContactService(nil, linkStore, pub, slog.New(slog.NewTextHandler(io.Discard, nil))).(*contactService)

	return svc, linkStore, pub
}

func linkReq(source, target *model.Contact) *model.LinkContactsRequest {
	return &model.LinkContactsRequest{
		DomainID: testDomain, SourceID: source.ID, TargetID: target.ID,
		AppID: "app", SessionID: "session", DeviceID: "device",
	}
}

func TestLink_Idempotent(t *testing.T) {
	source := newGuest(map[string]string{"a": "1"}, "+380501112233")
	target := newGuest(nil, "")
	svc, st, pub := newLinkService(t, source, target)
	ctx := context.Background()

	first, err := svc.Link(ctx, linkReq(source, target))
	if err != nil {
		t.Fatalf("first link: %v", err)
	}

	if first.AlreadyLinked || first.State != model.ContactLinkStatePending || first.TargetID != target.ID {
		t.Fatalf("unexpected first link: %+v", first)
	}

	if first.Copied["phone"] != "+380501112233" {
		t.Fatalf("copied audit misses phone: %+v", first.Copied)
	}

	// The guest gets new data after the link: a retry must not copy it.
	st.contacts[source.ID].Metadata["b"] = "2"

	second, err := svc.Link(ctx, linkReq(source, target))
	if err != nil {
		t.Fatalf("second link: %v", err)
	}

	if !second.AlreadyLinked || second.TargetID != target.ID {
		t.Fatalf("expected already linked, got %+v", second)
	}

	if _, ok := st.contacts[target.ID].Metadata["guest.b"]; ok {
		t.Fatal("retry copied guest data again")
	}

	if len(pub.events) != 1 {
		t.Fatalf("expected exactly one event, got %d", len(pub.events))
	}

	ev, ok := pub.events[0].(*events.ContactLinked)
	if !ok || ev.Topic() != "contact.linked" || ev.SourceID != source.ID || ev.TargetID != target.ID ||
		ev.DomainID != testDomain || ev.AppID != "app" {
		t.Fatalf("unexpected event: %#v", pub.events[0])
	}

	// Complete is idempotent: completed_at is set once.
	done, err := svc.CompleteLink(ctx, &model.CompleteContactLinkRequest{DomainID: testDomain, SourceID: source.ID})
	if err != nil || done.State != model.ContactLinkStateCompleted || done.CompletedAt == nil {
		t.Fatalf("complete: %+v, %v", done, err)
	}

	again, err := svc.CompleteLink(ctx, &model.CompleteContactLinkRequest{DomainID: testDomain, SourceID: source.ID})
	if err != nil || !again.CompletedAt.Equal(*done.CompletedAt) {
		t.Fatalf("second complete: %+v, %v", again, err)
	}

	byTarget, err := svc.GetLink(ctx, &model.GetContactLinkRequest{DomainID: testDomain, TargetID: target.ID})
	if err != nil || byTarget.SourceID != source.ID {
		t.Fatalf("get by target: %+v, %v", byTarget, err)
	}
}

func TestLink_SourceLinkedToAnotherTarget(t *testing.T) {
	source, target, other := newGuest(nil, ""), newGuest(nil, ""), newGuest(nil, "")
	svc, _, pub := newLinkService(t, source, target, other)
	ctx := context.Background()

	if _, err := svc.Link(ctx, linkReq(source, target)); err != nil {
		t.Fatalf("link: %v", err)
	}

	_, err := svc.Link(ctx, linkReq(source, other))
	if code := errors.Code(err); code != codes.AlreadyExists {
		t.Fatalf("expected AlreadyExists, got %v (%v)", code, err)
	}

	if len(pub.events) != 1 {
		t.Fatalf("expected one event, got %d", len(pub.events))
	}
}

func TestLink_CrossDomain(t *testing.T) {
	source, target := newGuest(nil, "+380501112233"), newGuest(nil, "")
	target.DomainID = testDomain + 1
	svc, st, pub := newLinkService(t, source, target)

	_, err := svc.Link(context.Background(), linkReq(source, target))
	if code := errors.Code(err); code != codes.NotFound {
		t.Fatalf("expected NotFound, got %v (%v)", code, err)
	}

	if len(st.links) != 0 || len(pub.events) != 0 || st.contacts[target.ID].Phone != "" {
		t.Fatal("cross-domain link must not change anything")
	}
}

func TestLink_BotSource(t *testing.T) {
	source, target := newGuest(nil, ""), newGuest(nil, "")
	source.IsBot = true
	svc, st, _ := newLinkService(t, source, target)

	_, err := svc.Link(context.Background(), linkReq(source, target))
	if code := errors.Code(err); code != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition, got %v (%v)", code, err)
	}

	if len(st.links) != 0 {
		t.Fatal("bot source must not be linked")
	}
}

func TestLink_SameContact(t *testing.T) {
	source := newGuest(nil, "")
	svc, _, _ := newLinkService(t, source)

	_, err := svc.Link(context.Background(), linkReq(source, source))
	if code := errors.Code(err); code != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v (%v)", code, err)
	}
}

func TestLink_TargetValuesWin(t *testing.T) {
	source := newGuest(map[string]string{"a": "guest-a", "b": "guest-b"}, "+380501112233", "telegram", "web")
	target := newGuest(map[string]string{"guest.a": "target-a", "email": "t@example.com"}, "+380661112233", "web")
	svc, st, _ := newLinkService(t, source, target)

	link, err := svc.Link(context.Background(), linkReq(source, target))
	if err != nil {
		t.Fatalf("link: %v", err)
	}

	got := st.contacts[target.ID]
	if got.Phone != "+380661112233" {
		t.Fatalf("target phone overwritten: %q", got.Phone)
	}

	want := map[string]string{"guest.a": "target-a", "guest.b": "guest-b", "email": "t@example.com"}
	if !maps.Equal(got.Metadata, want) {
		t.Fatalf("target metadata = %v, want %v", got.Metadata, want)
	}

	if len(got.Via) != 2 || got.Via[0].Via != "web" || got.Via[1].Via != "telegram" {
		t.Fatalf("via union failed: %+v", got.Via)
	}

	if _, ok := link.Copied["phone"]; ok {
		t.Fatalf("audit records a phone that was not copied: %+v", link.Copied)
	}

	md, _ := link.Copied["metadata"].(map[string]any)
	if len(md) != 1 || md["guest.b"] != "guest-b" {
		t.Fatalf("audit metadata = %+v", link.Copied["metadata"])
	}

	via, _ := link.Copied["via"].([]any)
	if len(via) != 1 || via[0] != "telegram" {
		t.Fatalf("audit via = %+v", link.Copied["via"])
	}
}

func TestGetLink_Validate(t *testing.T) {
	svc, _, _ := newLinkService(t)

	_, err := svc.GetLink(context.Background(), &model.GetContactLinkRequest{DomainID: testDomain})
	if code := errors.Code(err); code != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", code)
	}

	_, err = svc.GetLink(context.Background(), &model.GetContactLinkRequest{DomainID: testDomain, SourceID: uuid.New()})
	if code := errors.Code(err); code != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", code)
	}
}

func TestGetLink_ByTargetPrefersPending(t *testing.T) {
	first, second, target := newGuest(nil, ""), newGuest(nil, ""), newGuest(nil, "")
	svc, _, _ := newLinkService(t, first, second, target)
	ctx := context.Background()

	// first -> target stays pending (thread merge failed), second -> target completes later.
	if _, err := svc.Link(ctx, linkReq(first, target)); err != nil {
		t.Fatalf("link first: %v", err)
	}

	time.Sleep(time.Millisecond)

	if _, err := svc.Link(ctx, linkReq(second, target)); err != nil {
		t.Fatalf("link second: %v", err)
	}

	if _, err := svc.CompleteLink(ctx, &model.CompleteContactLinkRequest{DomainID: testDomain, SourceID: second.ID}); err != nil {
		t.Fatalf("complete second: %v", err)
	}

	got, err := svc.GetLink(ctx, &model.GetContactLinkRequest{DomainID: testDomain, TargetID: target.ID})
	if err != nil || got.SourceID != first.ID || got.State != model.ContactLinkStatePending {
		t.Fatalf("expected pending link of the first guest, got %+v, %v", got, err)
	}

	if _, err := svc.CompleteLink(ctx, &model.CompleteContactLinkRequest{DomainID: testDomain, SourceID: first.ID}); err != nil {
		t.Fatalf("complete first: %v", err)
	}

	// All completed: the newest link wins.
	got, err = svc.GetLink(ctx, &model.GetContactLinkRequest{DomainID: testDomain, TargetID: target.ID})
	if err != nil || got.SourceID != second.ID {
		t.Fatalf("expected newest link, got %+v, %v", got, err)
	}
}
