package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	CreateStudentWithSession(ctx context.Context, fullName, group, email, passwordHash string, session SessionToCreate) (User, error)
	UpdateStudentProfile(ctx context.Context, userID, fullName, email string) (User, error)
	FindUserByEmail(ctx context.Context, email string) (UserRecord, error)
	FindCuratorByFullName(ctx context.Context, fullName string) (UserRecord, error)
	CreateSession(ctx context.Context, userID string, session SessionToCreate) error
	FindActiveSession(ctx context.Context, tokenHash []byte) (SessionRecord, error)
	RotateCSRF(ctx context.Context, sessionID string, csrfHash []byte) error
	GetCSRFHash(ctx context.Context, sessionID string) ([]byte, error)
	RevokeSession(ctx context.Context, sessionID string) error
	CreatePrivilegedUser(ctx context.Context, fullName, email, passwordHash string, role Role) error
	InspectOrganizerInvite(ctx context.Context, tokenHash []byte) (OrganizerInvitePreview, error)
	CreateOrganizerWithInviteSession(ctx context.Context, tokenHash []byte, fullName, email, passwordHash string, session SessionToCreate) (User, error)
}

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) CreateStudentWithSession(ctx context.Context, fullName, group, email, passwordHash string, session SessionToCreate) (User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin registration transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var groupID, canonicalGroup string
	err = tx.QueryRow(ctx,
		"SELECT g.id::text,g.name FROM student_groups g "+
			"JOIN curator_group_assignments a ON a.student_group_id=g.id "+
			"JOIN users c ON c.id=a.curator_id AND c.role='curator' "+
			"WHERE lower(g.name)=lower($1) "+
			"FOR SHARE OF g, a, c",
		group,
	).Scan(&groupID, &canonicalGroup)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrStudentGroupNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find registered student group: %w", err)
	}

	var user User
	query := "INSERT INTO users (full_name, student_group, student_group_id, email, password_hash, role) " +
		"VALUES ($1,$2,$3,$4,$5,'student') " +
		"RETURNING id::text, email, full_name, student_group, student_group_id::text, organization_id::text, role, created_at"
	err = tx.QueryRow(ctx, query, fullName, canonicalGroup, groupID, email, passwordHash).Scan(
		&user.ID, &user.Email, &user.FullName, &user.Group, &user.GroupID, &user.OrganizationID, &user.Role, &user.CreatedAt,
	)
	if err != nil {
		return User{}, translatePostgresError(err)
	}
	_, err = tx.Exec(ctx, "INSERT INTO sessions (user_id, token_hash, csrf_token_hash, expires_at) VALUES ($1,$2,$3,$4)", user.ID, session.TokenHash, session.CSRFHash, session.ExpiresAt)
	if err != nil {
		return User{}, fmt.Errorf("create registration session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit registration transaction: %w", err)
	}
	return user, nil
}

func (r *PostgresRepository) UpdateStudentProfile(ctx context.Context, userID, fullName, email string) (User, error) {
	var user User
	err := r.pool.QueryRow(ctx,
		"UPDATE users SET full_name=$2,email=$3,updated_at=clock_timestamp() "+
			"WHERE id=$1 AND role='student' "+
			"RETURNING id::text,email,full_name,student_group,student_group_id::text,organization_id::text,role,created_at",
		userID, fullName, email,
	).Scan(&user.ID, &user.Email, &user.FullName, &user.Group, &user.GroupID, &user.OrganizationID, &user.Role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, translatePostgresError(err)
	}
	return user, nil
}

func (r *PostgresRepository) FindUserByEmail(ctx context.Context, email string) (UserRecord, error) {
	var record UserRecord
	// The public demo curator has a known login address. Other curators sign in by name.
	query := "SELECT id::text,email,full_name,student_group,student_group_id::text,organization_id::text,role,created_at,password_hash " +
		"FROM users WHERE lower(email)=lower($1) AND (role <> 'curator' OR lower(email)='curator@campusflow.test')"
	err := r.pool.QueryRow(ctx, query, email).Scan(
		&record.ID, &record.Email, &record.FullName, &record.Group, &record.GroupID, &record.OrganizationID,
		&record.Role, &record.CreatedAt, &record.PasswordHash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserRecord{}, ErrNotFound
	}
	if err != nil {
		return UserRecord{}, fmt.Errorf("find user by email: %w", err)
	}
	return record, nil
}

func (r *PostgresRepository) FindCuratorByFullName(ctx context.Context, fullName string) (UserRecord, error) {
	rows, err := r.pool.Query(ctx,
		"SELECT id::text,CASE WHEN email LIKE '%@campus.invalid' THEN '' ELSE email END,full_name,"+
			"student_group,student_group_id::text,organization_id::text,role,created_at,password_hash "+
			"FROM users WHERE role='curator' "+
			"AND lower(regexp_replace(btrim(full_name), '[[:space:]]+', ' ', 'g'))=lower($1) "+
			"ORDER BY id LIMIT 2",
		fullName,
	)
	if err != nil {
		return UserRecord{}, fmt.Errorf("find curator by normalized full name: %w", err)
	}
	defer rows.Close()

	var record UserRecord
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return UserRecord{}, fmt.Errorf("iterate curator login matches: %w", err)
		}
		return UserRecord{}, ErrNotFound
	}
	if err := rows.Scan(
		&record.ID, &record.Email, &record.FullName, &record.Group, &record.GroupID,
		&record.OrganizationID, &record.Role, &record.CreatedAt, &record.PasswordHash,
	); err != nil {
		return UserRecord{}, fmt.Errorf("scan curator login match: %w", err)
	}
	if rows.Next() {
		return UserRecord{}, ErrAmbiguousCuratorLogin
	}
	if err := rows.Err(); err != nil {
		return UserRecord{}, fmt.Errorf("iterate curator login matches: %w", err)
	}
	return record, nil
}

func (r *PostgresRepository) CreateSession(ctx context.Context, userID string, session SessionToCreate) error {
	_, err := r.pool.Exec(ctx, "INSERT INTO sessions (user_id,token_hash,csrf_token_hash,expires_at) VALUES ($1,$2,$3,$4)", userID, session.TokenHash, session.CSRFHash, session.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}
func (r *PostgresRepository) FindActiveSession(ctx context.Context, tokenHash []byte) (SessionRecord, error) {
	var result SessionRecord
	query := "SELECT s.id::text,s.csrf_token_hash,u.id::text,CASE WHEN u.role='curator' AND u.email LIKE '%@campus.invalid' THEN '' ELSE u.email END,u.full_name,u.student_group," +
		"u.student_group_id::text,u.organization_id::text,u.role,u.created_at " +
		"FROM sessions s JOIN users u ON u.id=s.user_id " +
		"WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>clock_timestamp()"
	err := r.pool.QueryRow(ctx, query, tokenHash).Scan(
		&result.SessionID, &result.CSRFHash, &result.User.ID, &result.User.Email, &result.User.FullName,
		&result.User.Group, &result.User.GroupID, &result.User.OrganizationID, &result.User.Role, &result.User.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionRecord{}, ErrInvalidSession
	}
	if err != nil {
		return SessionRecord{}, fmt.Errorf("find active session: %w", err)
	}
	return result, nil
}
func (r *PostgresRepository) RotateCSRF(ctx context.Context, sessionID string, csrfHash []byte) error {
	tag, err := r.pool.Exec(ctx, "UPDATE sessions SET csrf_token_hash=$2,last_seen_at=clock_timestamp() WHERE id=$1 AND revoked_at IS NULL AND expires_at>clock_timestamp()", sessionID, csrfHash)
	if err != nil {
		return fmt.Errorf("rotate csrf token: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidSession
	}
	return nil
}
func (r *PostgresRepository) GetCSRFHash(ctx context.Context, sessionID string) ([]byte, error) {
	var hash []byte
	err := r.pool.QueryRow(ctx, "SELECT csrf_token_hash FROM sessions WHERE id=$1 AND revoked_at IS NULL AND expires_at>clock_timestamp()", sessionID).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidSession
	}
	if err != nil {
		return nil, fmt.Errorf("read csrf hash: %w", err)
	}
	return hash, nil
}
func (r *PostgresRepository) RevokeSession(ctx context.Context, sessionID string) error {
	tag, err := r.pool.Exec(ctx, "UPDATE sessions SET revoked_at=clock_timestamp() WHERE id=$1 AND revoked_at IS NULL", sessionID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvalidSession
	}
	return nil
}
func (r *PostgresRepository) CreatePrivilegedUser(ctx context.Context, fullName, email, passwordHash string, role Role) error {
	if role != RoleCurator {
		_, err := r.pool.Exec(ctx, "INSERT INTO users (full_name,student_group,email,password_hash,role) VALUES ($1,NULL,$2,$3,$4)", fullName, email, passwordHash, role)
		if err != nil {
			return translatePostgresError(err)
		}
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin curator account creation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		"SELECT pg_advisory_xact_lock(hashtextextended(lower(regexp_replace(btrim($1), '[[:space:]]+', ' ', 'g')), 0))",
		fullName,
	); err != nil {
		return fmt.Errorf("lock normalized curator name: %w", err)
	}

	var exists bool
	if err := tx.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM users WHERE role='curator' "+
			"AND lower(regexp_replace(btrim(full_name), '[[:space:]]+', ' ', 'g'))=lower($1))",
		normalizeFullName(fullName),
	).Scan(&exists); err != nil {
		return fmt.Errorf("check existing curator name: %w", err)
	}
	if exists {
		return ErrCuratorFullNameAlreadyExists
	}

	if _, err := tx.Exec(ctx,
		"INSERT INTO users (full_name,student_group,email,password_hash,role) VALUES ($1,NULL,$2,$3,$4)",
		fullName, email, passwordHash, role,
	); err != nil {
		return translatePostgresError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit curator account creation: %w", err)
	}
	return nil
}

func translatePostgresError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case "users_email_unique":
			return ErrEmailAlreadyExists
		case "users_curator_full_name_unique":
			return ErrCuratorFullNameAlreadyExists
		}
	}
	return err
}

func (r *PostgresRepository) InspectOrganizerInvite(ctx context.Context, tokenHash []byte) (OrganizerInvitePreview, error) {
	var preview OrganizerInvitePreview
	err := r.pool.QueryRow(ctx,
		"SELECT i.organization_id::text,o.name,i.expires_at "+
			"FROM organizer_invites i JOIN organizations o ON o.id=i.organization_id "+
			"WHERE i.token_hash=$1 AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>clock_timestamp()",
		tokenHash,
	).Scan(&preview.OrganizationID, &preview.OrganizationName, &preview.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrganizerInvitePreview{}, ErrOrganizerInviteInvalid
	}
	if err != nil {
		return OrganizerInvitePreview{}, fmt.Errorf("inspect organizer invitation: %w", err)
	}
	return preview, nil
}

func (r *PostgresRepository) CreateOrganizerWithInviteSession(ctx context.Context, tokenHash []byte, fullName, email, passwordHash string, session SessionToCreate) (User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin organizer invitation acceptance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var inviteID, organizationID string
	err = tx.QueryRow(ctx,
		"SELECT i.id::text,i.organization_id::text "+
			"FROM organizer_invites i "+
			"WHERE i.token_hash=$1 AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>clock_timestamp() "+
			"FOR UPDATE",
		tokenHash,
	).Scan(&inviteID, &organizationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrOrganizerInviteInvalid
	}
	if err != nil {
		return User{}, fmt.Errorf("lock organizer invitation: %w", err)
	}

	var user User
	err = tx.QueryRow(ctx,
		"INSERT INTO users (full_name,student_group,student_group_id,organization_id,email,password_hash,role) "+
			"VALUES ($1,NULL,NULL,$2,$3,$4,'organizer') "+
			"RETURNING id::text,email,full_name,student_group,student_group_id::text,organization_id::text,role,created_at",
		fullName, organizationID, email, passwordHash,
	).Scan(&user.ID, &user.Email, &user.FullName, &user.Group, &user.GroupID, &user.OrganizationID, &user.Role, &user.CreatedAt)
	if err != nil {
		return User{}, translatePostgresError(err)
	}

	tag, err := tx.Exec(ctx,
		"UPDATE organizer_invites SET used_at=clock_timestamp(),accepted_by_user_id=$2 "+
			"WHERE id=$1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at>clock_timestamp()",
		inviteID, user.ID,
	)
	if err != nil {
		return User{}, fmt.Errorf("consume organizer invitation: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return User{}, ErrOrganizerInviteInvalid
	}
	if _, err := tx.Exec(ctx,
		"INSERT INTO sessions (user_id,token_hash,csrf_token_hash,expires_at) VALUES ($1,$2,$3,$4)",
		user.ID, session.TokenHash, session.CSRFHash, session.ExpiresAt,
	); err != nil {
		return User{}, fmt.Errorf("create organizer registration session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit organizer invitation acceptance: %w", err)
	}
	return user, nil
}
