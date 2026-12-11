package postgres

import (
	"context"
	"fmt"

	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/im-contact-service/infra/db/pg"
	"github.com/webitel/im-contact-service/internal/model"
	"github.com/webitel/im-contact-service/internal/store"
	"github.com/webitel/im-contact-service/internal/store/queries"
)

var _ store.ContactStore = (*contactStore)(nil)

type contactStore struct {
	db *pg.PgxDB
}

func NewContactStore(db *pg.PgxDB) *contactStore {
	return &contactStore{
		db: db,
	}
}

// Create implements [store.ContactStore].
func (c *contactStore) Create(ctx context.Context, contact *model.Contact) (*model.Contact, error) {
	var (
		query = `
			insert into im_contact.contact(
				domain_id, issuer_id, subject_id,
				application_id, type, name, chat_display_name, username, metadata, is_bot, phone
			)
			values(
				@domain_id, @issuer_id, @subject_id,
				@application_id, @type, @name, @chat_display_name, @username, @metadata, @is_bot, @phone
			)
			returning
				id, domain_id, created_at, updated_at, subject_id,
				issuer_id, application_id, type, name, chat_display_name, username, metadata, is_bot, phone
		`
		args = pgx.NamedArgs{
			"domain_id":         contact.DomainID,
			"issuer_id":         contact.IssuerID,
			"subject_id":        contact.SubjectID,
			"application_id":    contact.ApplicationID,
			"type":              contact.Type,
			"name":              contact.Name,
			"chat_display_name": contact.ChatDisplayName,
			"username":          contact.Username,
			"metadata":          contact.Metadata,
			"is_bot":            contact.IsBot,
			"phone":             contact.Phone,
		}
		result *model.Contact
	)

	row, err := c.db.Master().Query(ctx, query, args)
	if err != nil {
		return nil, errors.Internal("executing create contact query", errors.WithID("postgres.contact_store.create"), errors.WithCause(err))
	}

	if result, err = pgx.CollectExactlyOneRow(row, pgx.RowToAddrOfStructByNameLax[model.Contact]); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				return nil, errors.New("conflict: contact already exists", errors.WithCause(err), errors.WithCode(codes.AlreadyExists), errors.WithID("postgres.contact_store.create"))
			}
		}

		return nil, errors.Internal("collecting create contact query result", errors.WithCause(err), errors.WithID("postgres.contact_store.create"))
	}

	return result, nil
}

// Delete implements [store.ContactStore].
func (c *contactStore) Delete(ctx context.Context, command *model.DeleteContactRequest) error {
	var (
		query = `
			delete from im_contact.contact
			where domain_id = @domain_id and id = @id
		`
		args = pgx.NamedArgs{
			"id":        command.ID,
			"domain_id": command.DomainID,
		}
	)

	if _, err := c.db.Master().Exec(ctx, query, args); err != nil {
		return fmt.Errorf("failed to delete contact: %v", err)
	}

	return nil
}

func (c *contactStore) Search(ctx context.Context, filter *model.ContactSearchRequest) ([]*model.Contact, error) {
	stmt, args, err := c.prepareContactSearchQuery(filter)
	if err != nil {
		return nil, err
	}

	rows, err := c.db.Master().Query(ctx, stmt, args...)
	if err != nil {
		return nil, errors.Internal("querying contact search query", errors.WithCause(err), errors.WithID("postgres.contact_store.search"))
	}

	contacts, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByNameLax[model.Contact])
	if err != nil {
		return nil, errors.Internal(
			"collecting contact search query result",
			errors.WithCause(err),
			errors.WithID("postgres.contact_store.search"),
			errors.WithValue("details", pg.ExtractPgErrorMap(err)),
		)
	}

	return contacts, nil
}

func (c *contactStore) prepareContactSearchQuery(filter *model.ContactSearchRequest) (string, []any, error) {
	const (
		contactAlias string = "c"
		viaAlias     string = "v"
	)

	const (
		linkVia int = 1 << iota
	)

	links := 0
	viaJoin := func(selectBuilder sq.SelectBuilder) sq.SelectBuilder {
		if links&linkVia != 0 {
			return selectBuilder
		}

		links |= linkVia

		selectBuilder = selectBuilder.LeftJoin(
			`lateral (
				select jsonb_agg(to_jsonb(v.*)) as via
				from "im_contact"."via" v
				where v.contact_id = c.id
			) v on true`,
		)

		return selectBuilder
	}

	viaLeftJoin := func(selectBuilder sq.SelectBuilder) sq.SelectBuilder {
		if links&linkVia != 0 {
			return selectBuilder
		}

		links |= linkVia

		selectBuilder = selectBuilder.LeftJoin("im_contact.via v on v.contact_id = c.id")

		return selectBuilder
	}

	searchFields := filter.Fields
	if len(searchFields) > 0 {
		if searchFields = store.SanitizeFields(searchFields, model.ContactAllowedFields()); len(searchFields) == 0 {
			return "", nil, errors.InvalidArgument("zero requested fields are allowed", errors.WithID("postgres.contact_store.prepare_contact_search_query"))
		}
	} else {
		searchFields = new(model.Contact).DefaultFields()
	}

	contactSelect := (sq.SelectBuilder{}).From((*model.Contact)(nil).TableName() + " " + contactAlias).PlaceholderFormat(sq.Dollar)

	for _, field := range searchFields {
		switch field {
		case "via":
			contactSelect = viaJoin(contactSelect)
			contactSelect = contactSelect.Columns(Ident(viaAlias, field))
		default:
			contactSelect = contactSelect.Columns(Ident(contactAlias, field))
		}
	}

	contactSelect = ApplyPaging(int(filter.Page), int(filter.Size), contactSelect)

	var err error

	contactSelect, err = ApplySortOrDefault(model.ContactAllowedFields(), filter.Sort, model.ContactDefaultSort(), contactSelect)
	if err != nil {
		return "", nil, err
	}

	if filter.DomainID != nil && *filter.DomainID > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "domain_id"): *filter.DomainID})
	}

	if len(filter.IDs) > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "id"): filter.IDs})
	}

	if q := filter.Q; q != nil && *q != "" {
		searchPattern := *q + "%"
		contactSelect = contactSelect.Where(sq.Or{
			sq.ILike{Ident(contactAlias, "username"): searchPattern},
			sq.ILike{Ident(contactAlias, "name"): searchPattern},
		})
	}

	if len(filter.Apps) > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "application_id"): filter.Apps})
	}

	if len(filter.Issuers) > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "issuer_id"): filter.Issuers})
	}

	if len(filter.Types) > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "type"): filter.Types})
	}

	if len(filter.Subjects) > 0 {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "subject_id"): filter.Subjects})
	}

	if filter.OnlyBots != nil {
		contactSelect = contactSelect.Where(sq.Eq{Ident(contactAlias, "is_bot"): *filter.OnlyBots})
	}

	if filter.Via != "" {
		if linkVia&links != 0 {
			jsonCriteria := fmt.Sprintf(`[{"via":"%s"}]`, filter.Via)

			contactSelect = contactSelect.Where(
				sq.Expr(fmt.Sprintf("%s.via @> ?::jsonb", viaAlias), jsonCriteria),
			)
		} else {
			contactSelect = viaLeftJoin(contactSelect)
			contactSelect = contactSelect.Where(sq.Eq{Ident(viaAlias, "via"): filter.Via})
		}
	}

	stmt, args, err := contactSelect.ToSql()
	if err != nil {
		return "", nil, errors.New("building stmt for contact search", errors.WithCause(err), errors.WithCode(codes.FailedPrecondition), errors.WithID("postgres.contact_store.prepare_contact_search_query"))
	}

	return stmt, args, nil
}

// Update implements [store.ContactStore].
func (c *contactStore) Update(ctx context.Context, updater *model.UpdateContactRequest) (*model.Contact, error) {
	var (
		query = `
			update im_contact.contact
			set
				name = coalesce(@name, name),
				username = coalesce(@username, username),
				metadata = coalesce(@metadata, metadata),
				subject_id = coalesce(@subject, subject_id),
				updated_at = now()
			where domain_id = @domain_id
				and id = @id
			returning id, domain_id, created_at, updated_at, subject_id,
				issuer_id, application_id, type, name, chat_display_name, username, metadata, is_bot, phone
		`
		args = pgx.NamedArgs{
			"id":        updater.ID,
			"domain_id": updater.DomainID,
			"name":      updater.Name,
			"username":  updater.Username,
			"metadata":  updater.Metadata,
			"subject":   updater.Subject,
		}
		result *model.Contact
	)

	rows, err := c.db.Master().Query(ctx, query, args)
	if err != nil {
		return nil, fmt.Errorf("error creating contact: %v", err)
	}

	if result, err = pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByNameLax[model.Contact]); err != nil {
		return nil, fmt.Errorf("error creating contact: %v", err)
	}

	return result, nil
}

func (c *contactStore) ClearByDomain(ctx context.Context, domainID int) error {
	var (
		query = `
			delete from im_contact.contact
			where domain_id = @domain_id
		`
		args = pgx.NamedArgs{
			"domain_id": domainID,
		}
	)

	if _, err := c.db.Master().Exec(ctx, query, args); err != nil {
		return fmt.Errorf("contactStore.ClearByDomain (id = %d): %w", domainID, err)
	}

	return nil
}

func (c *contactStore) DeleteBotByFlowID(ctx context.Context, flowID string) error {
	var (
		query = `
			delete from im_contact.contact
			where is_bot = TRUE AND subject_id = @flow_id
		`
		args = pgx.NamedArgs{
			"flow_id": flowID,
		}
	)

	if _, err := c.db.Master().Exec(ctx, query, args); err != nil {
		return errors.Internal("error occurred while executing query", errors.WithCause(err))
	}

	return nil
}

func (c *contactStore) PartialUpdate(ctx context.Context, query queries.Query) (*model.Contact, error) {
	sql, args, err := query.ToSQL()
	if err != nil {
		return nil, err
	}

	rows, err := c.db.Master().Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}

	contact, err := pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByNameLax[model.Contact])
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, store.ErrUpdatedContactNotFound
		}

		return nil, err
	}

	return contact, nil
}

// upsertMetadataExpr is the metadata of an upserted contact: the incoming
// metadata merged with the existing guest.* keys (copied from a linked guest
// contact, see contact_link), which the caller of the upsert does not know about.
const upsertMetadataExpr = `(
	select
		case
			when count(g.key) = 0 then excluded.metadata
			else coalesce(excluded.metadata, '{}'::jsonb) || jsonb_object_agg(g.key, g.value)
		end
	from jsonb_each(
		case
			when jsonb_typeof("im_contact"."contact"."metadata") = 'object' then "im_contact"."contact"."metadata"
			else '{}'::jsonb
		end
	) g
	where g.key like '` + model.GuestMetadataPrefix + `%'
)`

func (c *contactStore) Upsert(ctx context.Context, contact *model.Contact) (*model.Contact, bool, error) {
	stmt := `
		with ins as (
			insert into "im_contact"."contact" (
				"domain_id", "issuer_id", "subject_id", "application_id", "type", "name", "chat_display_name", "username", "metadata", "phone"
			)
			values (
				@DomainID, @Iss, @Sub, @App, @Type, @Name, @ChatDisplayName, @Username, @Metadata, @Phone
			)
			on conflict ("domain_id", "issuer_id", "subject_id")
			do update set
				"updated_at" = now(),
				"name" = excluded.name,
				"chat_display_name" = excluded.chat_display_name,
			 	"username" = excluded.username,
				-- Guest metadata copied on contact link (guest.*) survives the upsert.
				"metadata" = ` + upsertMetadataExpr + `,
				-- An upsert without a phone keeps the known one.
				"phone" = coalesce(nullif(excluded.phone, ''), "im_contact"."contact"."phone")
			where
				("im_contact"."contact"."name", "im_contact"."contact"."chat_display_name", "im_contact"."contact"."username", "im_contact"."contact"."metadata", "im_contact"."contact"."phone")
				is distinct from
				(excluded.name, excluded.chat_display_name, excluded.username, ` + upsertMetadataExpr + `, coalesce(nullif(excluded.phone, ''), "im_contact"."contact"."phone"))
			returning
				id,
				domain_id,
				created_at,
				updated_at,
				issuer_id,
				application_id,
				subject_id,
				type,
				name,
				chat_display_name,
				username,
				metadata,
				phone,
				(xmax = 0) as is_insert
		)
		select *
		from ins
	 	union all
		select
			id,
			domain_id,
			created_at,
			updated_at,
			issuer_id,
			application_id,
			subject_id,
			type,
			name,
			chat_display_name,
			username,
			metadata,
			phone,
			false as is_insert from im_contact.contact
		where domain_id = @DomainID
		and issuer_id = @Iss
		and subject_id = @Sub
		and not exists (
			select 1
			from ins
		);
	`
	args := pgx.NamedArgs{
		"DomainID":        contact.DomainID,
		"Iss":             contact.IssuerID,
		"Sub":             contact.SubjectID,
		"App":             contact.ApplicationID,
		"Type":            contact.Type,
		"Name":            contact.Name,
		"ChatDisplayName": contact.ChatDisplayName,
		"Username":        contact.Username,
		"Metadata":        contact.Metadata,
		"Phone":           contact.Phone,
	}

	var (
		result   model.Contact
		isInsert bool
	)

	if err := c.db.Master().QueryRow(ctx, stmt, args).Scan(
		&result.ID,
		&result.DomainID,
		&result.CreatedAt,
		&result.UpdatedAt,
		&result.IssuerID,
		&result.ApplicationID,
		&result.SubjectID,
		&result.Type,
		&result.Name,
		&result.ChatDisplayName,
		&result.Username,
		&result.Metadata,
		&result.Phone,
		&isInsert,
	); err != nil {
		if ok, rerr := pg.ErrorIntegrityViolation(err); ok {
			return nil, false, errors.Wrap(rerr, errors.WithID("postgres.contact_store.upsert"))
		}

		return nil, false, errors.Internal("performing contact upsert", errors.WithCause(err), errors.WithID("postgres.contact_store.upsert"))
	}

	return &result, isInsert, nil
}

func (c *contactStore) Locate(ctx context.Context, locate *model.LocateContactRequest) (*model.Contact, error) {
	stmt, args, err := c.prepareLocateContactStore(locate)
	if err != nil {
		return nil, errors.InvalidArgument(
			"preparing locate contact stmt",
			errors.WithCause(err),
			errors.WithID("postgres.contact_store.locate"),
		)
	}

	rows, err := c.db.Master().Query(ctx, stmt, args...)
	if err != nil {
		return nil, errors.Internal("executing locate contact stmt", errors.WithCause(err), errors.WithID("postgres.contact_store.locate"))
	}

	contact, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByNameLax[model.Contact])
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.NotFound("contact doesn`t exist", errors.WithCause(err), errors.WithID("postgres.contact_store.locate"))
		}

		return nil, errors.Internal("collecting locate contact query result", errors.WithCause(err), errors.WithID("postgres.contact_store.locate"))
	}

	return contact, nil
}

func (c *contactStore) prepareLocateContactStore(locate *model.LocateContactRequest) (string, []any, error) {
	fields := make([]string, 0, len(model.ContactAllowedFields()))

	for _, field := range model.ContactAllowedFields() {
		switch field {
		case "via":
			fields = append(fields, Ident("v", field))
		default:
			fields = append(fields, Ident("c", field))
		}
	}

	locateContactSelectBuilder := sq.Select(fields...).From("im_contact.contact c").Limit(1).PlaceholderFormat(sq.Dollar)
	locateContactSelectBuilder = locateContactSelectBuilder.LeftJoin(`
		lateral (
			select jsonb_agg(to_jsonb(cv.*)) as via
			from im_contact.via cv
			where cv.contact_id = c.id
		) v on true
	`)

	locateContactSelectBuilder = locateContactSelectBuilder.Where(
		sq.Eq{
			"c.domain_id": locate.DC,
			"c.id":        locate.ID,
		},
	)

	return locateContactSelectBuilder.ToSql()
}
