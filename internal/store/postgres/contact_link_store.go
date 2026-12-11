package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/im-contact-service/infra/db/pg"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store"
)

var (
	_ store.ContactLinkStore = (*contactLinkStore)(nil)
	_ store.ContactLinkTx    = (*contactLinkTx)(nil)
)

// contactLinkColumns are the im_contact.contact_link columns scanned into [model.ContactLink].
const contactLinkColumns = `
	l.source_id, l.target_id, l.domain_id,
	coalesce(l.app_id, '') as app_id,
	coalesce(l.session_id, '') as session_id,
	coalesce(l.device_id, '') as device_id,
	l.state, l.copied, l.created_at, l.completed_at
`

type contactLinkStore struct {
	db *pg.PgxDB
}

func newContactLinkStore(db *pg.PgxDB) *contactLinkStore {
	return &contactLinkStore{db: db}
}

// RunInTx implements [store.ContactLinkStore].
func (s *contactLinkStore) RunInTx(ctx context.Context, fn func(ctx context.Context, tx store.ContactLinkTx) error) error {
	return pgx.BeginTxFunc(ctx, s.db.Master(), pgx.TxOptions{}, func(tx pgx.Tx) error {
		return fn(ctx, &contactLinkTx{tx: tx})
	})
}

// Complete implements [store.ContactLinkStore].
func (s *contactLinkStore) Complete(ctx context.Context, req *model.CompleteContactLinkRequest) (*model.ContactLink, error) {
	stmt := `
		update im_contact.contact_link l
		set
			state = @state,
			completed_at = coalesce(l.completed_at, now())
		where l.domain_id = @domain_id
			and l.source_id = @source_id
		returning ` + contactLinkColumns
	args := pgx.NamedArgs{
		"state":     model.ContactLinkStateCompleted,
		"domain_id": req.DomainID,
		"source_id": req.SourceID,
	}

	rows, err := s.db.Master().Query(ctx, stmt, args)
	if err != nil {
		return nil, errors.Internal("executing complete contact link stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.complete"))
	}

	return collectContactLink(rows, "postgres.contact_link_store.complete")
}

// Get implements [store.ContactLinkStore].
func (s *contactLinkStore) Get(ctx context.Context, req *model.GetContactLinkRequest) (*model.ContactLink, error) {
	stmt := `
		select ` + contactLinkColumns + `
		from im_contact.contact_link l
		where l.domain_id = @domain_id
	`
	args := pgx.NamedArgs{"domain_id": req.DomainID}

	if req.SourceID != uuid.Nil {
		stmt += ` and l.source_id = @source_id`
		args["source_id"] = req.SourceID
	} else {
		// A target may collect several sources. A pending link wins over completed
		// ones (its hand-over still has to be finished), then the newest one.
		stmt += ` and l.target_id = @target_id order by l.state asc, l.created_at desc, l.source_id desc limit 1`
		args["target_id"] = req.TargetID
	}

	rows, err := s.db.Master().Query(ctx, stmt, args)
	if err != nil {
		return nil, errors.Internal("executing get contact link stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.get"))
	}

	return collectContactLink(rows, "postgres.contact_link_store.get")
}

type contactLinkTx struct {
	tx pgx.Tx
}

// LockContacts implements [store.ContactLinkTx].
func (t *contactLinkTx) LockContacts(ctx context.Context, ids []uuid.UUID) ([]*model.Contact, error) {
	const (
		contactsStmt = `
			select
				id, domain_id, created_at, updated_at, subject_id, issuer_id, application_id,
				type, name, chat_display_name, username, metadata, is_bot, phone
			from im_contact.contact
			where id = any(@ids)
			order by id
			for update
		`
		viaStmt = `
			select contact_id, via, disable, disable_reason, metadata, created_at, updated_at
			from im_contact.via
			where contact_id = any(@ids)
			order by contact_id, via
		`
	)

	args := pgx.NamedArgs{"ids": ids}

	rows, err := t.tx.Query(ctx, contactsStmt, args)
	if err != nil {
		return nil, errors.Internal("executing lock contacts stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.lock_contacts"))
	}

	contacts, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByNameLax[model.Contact])
	if err != nil {
		return nil, errors.Internal("collecting locked contacts", errors.WithCause(err), errors.WithID("postgres.contact_link_store.lock_contacts"))
	}

	if len(contacts) == 0 {
		return contacts, nil
	}

	rows, err = t.tx.Query(ctx, viaStmt, args)
	if err != nil {
		return nil, errors.Internal("executing contacts via stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.lock_contacts"))
	}

	vias, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByNameLax[model.ViaCommunication])
	if err != nil {
		return nil, errors.Internal("collecting contacts via", errors.WithCause(err), errors.WithID("postgres.contact_link_store.lock_contacts"))
	}

	byID := make(map[uuid.UUID]*model.Contact, len(contacts))
	for _, contact := range contacts {
		byID[contact.ID] = contact
	}

	for _, via := range vias {
		if contact, ok := byID[via.ContactID]; ok {
			contact.Via = append(contact.Via, via)
		}
	}

	return contacts, nil
}

// InsertLink implements [store.ContactLinkTx].
func (t *contactLinkTx) InsertLink(ctx context.Context, link *model.ContactLink) (bool, error) {
	const stmt = `
		insert into im_contact.contact_link (
			source_id, target_id, domain_id, app_id, session_id, device_id, state, copied
		)
		values (
			@source_id, @target_id, @domain_id,
			nullif(@app_id::text, ''), nullif(@session_id::text, ''), nullif(@device_id::text, ''),
			@state, @copied::jsonb
		)
		on conflict (source_id) do nothing
	`

	copied := link.Copied
	if copied == nil {
		copied = make(map[string]any)
	}

	tag, err := t.tx.Exec(ctx, stmt, pgx.NamedArgs{
		"source_id":  link.SourceID,
		"target_id":  link.TargetID,
		"domain_id":  link.DomainID,
		"app_id":     link.AppID,
		"session_id": link.SessionID,
		"device_id":  link.DeviceID,
		"state":      link.State,
		"copied":     copied,
	})
	if err != nil {
		if ok, rerr := pg.ErrorIntegrityViolation(err); ok {
			return false, errors.Wrap(rerr, errors.WithID("postgres.contact_link_store.insert_link"))
		}

		return false, errors.Internal("executing insert contact link stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.insert_link"))
	}

	return tag.RowsAffected() == 1, nil
}

// GetLinkBySource implements [store.ContactLinkTx].
func (t *contactLinkTx) GetLinkBySource(ctx context.Context, domainID int, sourceID uuid.UUID) (*model.ContactLink, error) {
	stmt := `
		select ` + contactLinkColumns + `
		from im_contact.contact_link l
		where l.domain_id = @domain_id and l.source_id = @source_id
	`

	rows, err := t.tx.Query(ctx, stmt, pgx.NamedArgs{"domain_id": domainID, "source_id": sourceID})
	if err != nil {
		return nil, errors.Internal("executing get contact link stmt", errors.WithCause(err), errors.WithID("postgres.contact_link_store.get_link_by_source"))
	}

	return collectContactLink(rows, "postgres.contact_link_store.get_link_by_source")
}

// ApplyTransfer implements [store.ContactLinkTx].
func (t *contactLinkTx) ApplyTransfer(ctx context.Context, targetID uuid.UUID, transfer *model.ContactLinkTransfer) error {
	if transfer.IsEmpty() {
		return nil
	}

	const (
		// The target's values always win: the phone is set only when empty,
		// and the right-hand operand of || (the target metadata) wins on key clashes.
		contactStmt = `
			update im_contact.contact
			set
				phone = case when phone = '' then @phone::text else phone end,
				metadata = case
					when @metadata::jsonb = '{}'::jsonb then metadata
					else @metadata::jsonb || coalesce(metadata, '{}'::jsonb)
				end,
				updated_at = now()
			where id = @id
		`
		viaStmt = `
			insert into im_contact.via (contact_id, via, disable, disable_reason, metadata)
			values (@contact_id, @via, @disable, @disable_reason, @metadata)
			on conflict (contact_id, via) do nothing
		`
	)

	batch := &pgx.Batch{}

	if transfer.Phone != "" || len(transfer.Metadata) > 0 {
		metadata := transfer.Metadata
		if metadata == nil {
			metadata = make(map[string]string)
		}

		batch.Queue(contactStmt, pgx.NamedArgs{
			"id":       targetID,
			"phone":    transfer.Phone,
			"metadata": metadata,
		})
	}

	for _, via := range transfer.Via {
		batch.Queue(viaStmt, pgx.NamedArgs{
			"contact_id":     targetID,
			"via":            via.Via,
			"disable":        via.Disable,
			"disable_reason": via.DisableReason,
			"metadata":       via.Metadata,
		})
	}

	if err := t.tx.SendBatch(ctx, batch).Close(); err != nil {
		if ok, rerr := pg.ErrorIntegrityViolation(err); ok {
			return errors.Wrap(rerr, errors.WithID("postgres.contact_link_store.apply_transfer"))
		}

		return errors.Internal("applying contact link transfer", errors.WithCause(err), errors.WithID("postgres.contact_link_store.apply_transfer"))
	}

	return nil
}

func collectContactLink(rows pgx.Rows, id string) (*model.ContactLink, error) {
	link, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByNameLax[model.ContactLink])
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.NotFound("contact link not found", errors.WithCause(err), errors.WithID(id))
		}

		return nil, errors.Internal("collecting contact link", errors.WithCause(err), errors.WithID(id))
	}

	return link, nil
}
