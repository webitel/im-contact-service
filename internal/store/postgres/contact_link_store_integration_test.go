//go:build integration

package postgres

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/testcontainers/testcontainers-go"

	"github.com/webitel/im-contact-service/infra/db/pg"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store"
	"github.com/webitel/im-contact-service/migrations"
	testhelpers "github.com/webitel/im-contact-service/test/integration/test_helpers"
)

// newTestDB starts a disposable PostgreSQL container with all migrations applied.
func newTestDB(t *testing.T) *pg.PgxDB {
	t.Helper()

	testcontainers.SkipIfProviderIsNotHealthy(t)

	ctx := context.Background()

	container, err := testhelpers.NewPostgresContainer(ctx)
	if err != nil {
		t.Skipf("postgres container unavailable: %v", err)
	}

	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	conf, err := pgxpool.ParseConfig(container.ConnectionString)
	if err != nil {
		t.Fatal(err)
	}

	sqlDB := stdlib.OpenDB(*conf.ConnConfig)
	defer sqlDB.Close()

	versions, err := database.NewStore(database.DialectPostgres, "im_contact_schema_version")
	if err != nil {
		t.Fatal(err)
	}

	provider, err := goose.NewProvider("", sqlDB, migrations.EmbedMigrations, goose.WithStore(versions))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("migrations: %v", err)
	}

	db, err := pg.New(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), pg.ConnectionConfig{DSN: container.ConnectionString})
	if err != nil {
		t.Fatal(err)
	}

	return db
}

func TestContactLinkStore_Integration(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	contacts := NewContactStore(db)
	links := newContactLinkStore(db)
	vias := newViaStore(db)

	mustUpsert := func(c *model.Contact) *model.Contact {
		t.Helper()

		out, _, err := contacts.Upsert(ctx, c)
		if err != nil {
			t.Fatalf("upsert: %v", err)
		}

		return out
	}

	guest := mustUpsert(&model.Contact{
		BaseModel: model.BaseModel{DomainID: 1}, IssuerID: "im:app", SubjectID: uuid.NewString(),
		Type: "portal", Username: "guest", Phone: "+380501112233",
		Metadata: map[string]string{"a": "guest-a", "b": "guest-b", ".phone_number": "+380501112233"},
	})
	targetIn := &model.Contact{
		BaseModel: model.BaseModel{DomainID: 1}, IssuerID: "https://idp", SubjectID: "user-1",
		Type: "portal", Username: "user", Metadata: map[string]string{"guest.a": "target-a", "email": "u@example.com"},
	}
	target := mustUpsert(targetIn)

	for _, via := range []struct {
		contact uuid.UUID
		via     string
	}{{guest.ID, "web"}, {guest.ID, "telegram"}, {target.ID, "web"}} {
		if _, err := vias.Create(ctx, &model.CreateViaCommunicationCommand{ContactID: via.contact, Via: via.via}); err != nil {
			t.Fatalf("create via: %v", err)
		}
	}

	link := func(targetID uuid.UUID) (bool, *model.ContactLink, error) {
		var (
			inserted bool
			out      *model.ContactLink
		)

		err := links.RunInTx(ctx, func(ctx context.Context, tx store.ContactLinkTx) error {
			locked, err := tx.LockContacts(ctx, []uuid.UUID{guest.ID, targetID})
			if err != nil {
				return err
			}

			var source, dst *model.Contact

			for _, c := range locked {
				if c.ID == guest.ID {
					source = c
				} else {
					dst = c
				}
			}

			transfer := model.PlanContactLinkTransfer(source, dst)

			if inserted, err = tx.InsertLink(ctx, &model.ContactLink{
				SourceID: guest.ID, TargetID: targetID, DomainID: 1, AppID: "app",
				State: model.ContactLinkStatePending, Copied: transfer.Audit(),
			}); err != nil {
				return err
			}

			if out, err = tx.GetLinkBySource(ctx, 1, guest.ID); err != nil {
				return err
			}

			if !inserted {
				return nil
			}

			return tx.ApplyTransfer(ctx, targetID, transfer)
		})

		return inserted, out, err
	}

	inserted, got, err := link(target.ID)
	if err != nil || !inserted || got.State != model.ContactLinkStatePending || got.AppID != "app" || got.SessionID != "" {
		t.Fatalf("link: inserted=%v link=%+v err=%v", inserted, got, err)
	}

	if inserted, _, err = link(target.ID); err != nil || inserted {
		t.Fatalf("relink must not insert: inserted=%v err=%v", inserted, err)
	}

	located, err := contacts.Locate(ctx, &model.LocateContactRequest{ID: target.ID, DC: 1})
	if err != nil {
		t.Fatal(err)
	}

	if located.Phone != "+380501112233" {
		t.Fatalf("empty target phone must be filled, got %q", located.Phone)
	}

	wantMD := map[string]string{
		"guest.a": "target-a", "guest.b": "guest-b", "guest.phone_number": "+380501112233", "email": "u@example.com",
	}
	if !maps.Equal(located.Metadata, wantMD) {
		t.Fatalf("target metadata = %v, want %v", located.Metadata, wantMD)
	}

	if len(located.Via) != 2 {
		t.Fatalf("via union = %+v", located.Via)
	}

	// The JWT contact is upserted again on its next login: guest.* keys stay,
	// the other keys follow the incoming metadata.
	targetIn.Metadata = map[string]string{"email": "new@example.com"}
	upserted := mustUpsert(targetIn)

	wantMD = map[string]string{
		"guest.a": "target-a", "guest.b": "guest-b", "guest.phone_number": "+380501112233", "email": "new@example.com",
	}
	if !maps.Equal(upserted.Metadata, wantMD) {
		t.Fatalf("upserted metadata = %v, want %v", upserted.Metadata, wantMD)
	}

	// An upsert without metadata keeps guest.* keys too.
	targetIn.Metadata = nil
	wantMD = map[string]string{"guest.a": "target-a", "guest.b": "guest-b", "guest.phone_number": "+380501112233"}

	if upserted = mustUpsert(targetIn); !maps.Equal(upserted.Metadata, wantMD) {
		t.Fatalf("upserted metadata without input = %v", upserted.Metadata)
	}

	// A contact without guest.* keys keeps the plain upsert semantics.
	guestIn := *guest

	guestIn.Metadata = nil
	if upserted = mustUpsert(&guestIn); upserted.Metadata != nil {
		t.Fatalf("guest metadata = %v, want nil", upserted.Metadata)
	}

	done, err := links.Complete(ctx, &model.CompleteContactLinkRequest{DomainID: 1, SourceID: guest.ID})
	if err != nil || done.State != model.ContactLinkStateCompleted || done.CompletedAt == nil {
		t.Fatalf("complete: %+v, %v", done, err)
	}

	again, err := links.Complete(ctx, &model.CompleteContactLinkRequest{DomainID: 1, SourceID: guest.ID})
	if err != nil || !again.CompletedAt.Equal(*done.CompletedAt) {
		t.Fatalf("second complete: %+v, %v", again, err)
	}

	byTarget, err := links.Get(ctx, &model.GetContactLinkRequest{DomainID: 1, TargetID: target.ID})
	if err != nil || byTarget.SourceID != guest.ID || byTarget.Copied["phone"] != "+380501112233" {
		t.Fatalf("get by target: %+v, %v", byTarget, err)
	}

	if _, err := links.Get(ctx, &model.GetContactLinkRequest{DomainID: 2, SourceID: guest.ID}); err == nil {
		t.Fatal("link of another domain must not be found")
	}

	// A pending link wins over a newer completed one: its hand-over is not done yet.
	insertLink := func(sourceID uuid.UUID) {
		t.Helper()

		err := links.RunInTx(ctx, func(ctx context.Context, tx store.ContactLinkTx) error {
			_, err := tx.InsertLink(ctx, &model.ContactLink{
				SourceID: sourceID, TargetID: target.ID, DomainID: 1, State: model.ContactLinkStatePending,
			})

			return err
		})
		if err != nil {
			t.Fatalf("insert link: %v", err)
		}
	}

	newGuest := func() uuid.UUID {
		return mustUpsert(&model.Contact{
			BaseModel: model.BaseModel{DomainID: 1}, IssuerID: "im:app", SubjectID: uuid.NewString(),
			Type: "portal", Username: "guest",
		}).ID
	}

	pending, completed := newGuest(), newGuest()
	insertLink(pending)
	insertLink(completed)

	if _, err := links.Complete(ctx, &model.CompleteContactLinkRequest{DomainID: 1, SourceID: completed}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	byTarget, err = links.Get(ctx, &model.GetContactLinkRequest{DomainID: 1, TargetID: target.ID})
	if err != nil || byTarget.SourceID != pending || byTarget.State != model.ContactLinkStatePending {
		t.Fatalf("get by target must prefer the pending link: %+v, %v", byTarget, err)
	}
}
