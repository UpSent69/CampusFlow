package demodata

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DemoPassword is intentionally shared by the local development accounts only.
// Demo data is never created when APP_ENV is test or production.
const DemoPassword = "CampusDemo2026!"

const (
	demoOrganization = "Демо: Студенческий центр"
	demoGroupIS      = "ДЕМО-ИС-31"
	demoGroupDesign  = "ДЕМО-ДИ-32"
	demoCuratorName  = "Елена Смирнова (демо)"
)

type userSpec struct {
	email     string
	fullName  string
	role      string
	groupName string
	groupID   string
	orgID     string
}

type eventSpec struct {
	id          string
	title       string
	description string
	category    string
	location    string
	posterKey   string
	startsAt    time.Time
	endsAt      time.Time
	capacity    int
	status      string
}

type registrationSpec struct {
	eventID      string
	studentID    string
	attended     bool
	createdAt    time.Time
	qrAttendedAt *time.Time
}

// Seed installs a small, repeatable dataset for a local development instance.
// It only touches accounts and records reserved for the campusflow.test demo
// namespace; it never deletes user-created records.
func Seed(ctx context.Context, pool *pgxpool.Pool, hasher auth.PasswordHasher, now time.Time) error {
	if pool == nil {
		return fmt.Errorf("demo data requires a PostgreSQL pool")
	}
	if hasher == nil {
		return fmt.Errorf("demo data requires a password hasher")
	}

	passwordHash, err := hasher.HashPassword(DemoPassword)
	if err != nil {
		return fmt.Errorf("hash demo account password: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin demo data transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	organizationID, err := ensureOrganization(ctx, tx, demoOrganization)
	if err != nil {
		return err
	}
	groupISID, err := ensureGroup(ctx, tx, demoGroupIS)
	if err != nil {
		return err
	}
	groupDesignID, err := ensureGroup(ctx, tx, demoGroupDesign)
	if err != nil {
		return err
	}

	adminID, err := ensureUser(ctx, tx, userSpec{
		email: "admin@campusflow.test", fullName: "Ольга Громова",
		role: "admin",
	}, passwordHash)
	if err != nil {
		return err
	}
	organizerID, err := ensureUser(ctx, tx, userSpec{
		email: "organizer@campusflow.test", fullName: "Артём Волков",
		role: "organizer", orgID: organizationID,
	}, passwordHash)
	if err != nil {
		return err
	}
	curatorID, err := ensureUser(ctx, tx, userSpec{
		email: "curator@campusflow.test", fullName: demoCuratorName,
		role: "curator",
	}, passwordHash)
	if err != nil {
		return err
	}

	studentIDs := make([]string, 0, 4)
	students := []userSpec{
		{email: "student@campusflow.test", fullName: "Иван Петров", role: "student", groupName: demoGroupIS, groupID: groupISID},
		{email: "student2@campusflow.test", fullName: "Дарья Кузнецова", role: "student", groupName: demoGroupIS, groupID: groupISID},
		{email: "student3@campusflow.test", fullName: "Марк Соколов", role: "student", groupName: demoGroupDesign, groupID: groupDesignID},
		{email: "student4@campusflow.test", fullName: "Алина Морозова", role: "student", groupName: demoGroupDesign, groupID: groupDesignID},
	}
	for _, spec := range students {
		id, err := ensureUser(ctx, tx, spec, passwordHash)
		if err != nil {
			return err
		}
		studentIDs = append(studentIDs, id)
	}

	for _, groupID := range []string{groupISID, groupDesignID} {
		if err := ensureCuratorAssignment(ctx, tx, curatorID, groupID, adminID); err != nil {
			return err
		}
	}

	certificateSamples := certificateEvents(now)
	events := append(buildEvents(now), catalogEvents(now)...)
	events = append(events, certificateSamples[:]...)
	for _, item := range events {
		if err := insertEvent(ctx, tx, organizerID, item); err != nil {
			return err
		}
	}

	qrCheckIn := certificateSamples[0].startsAt.Add(15 * time.Minute)
	registrations := []registrationSpec{
		{eventID: events[0].id, studentID: studentIDs[0], createdAt: now.Add(-24 * time.Hour)},
		{eventID: events[0].id, studentID: studentIDs[1], createdAt: now.Add(-20 * time.Hour)},
		{eventID: events[1].id, studentID: studentIDs[2], createdAt: now.Add(-36 * time.Hour)},
		{eventID: events[2].id, studentID: studentIDs[3], createdAt: now.Add(-30 * time.Hour)},
		{eventID: events[8].id, studentID: studentIDs[0], attended: true, createdAt: events[8].startsAt.Add(-48 * time.Hour)},
		{eventID: events[8].id, studentID: studentIDs[1], attended: true, createdAt: events[8].startsAt.Add(-36 * time.Hour)},
		{eventID: events[8].id, studentID: studentIDs[2], attended: true, createdAt: events[8].startsAt.Add(-24 * time.Hour)},
		{eventID: events[8].id, studentID: studentIDs[3], createdAt: events[8].startsAt.Add(-24 * time.Hour)},
		{eventID: events[9].id, studentID: studentIDs[0], attended: true, createdAt: events[9].startsAt.Add(-48 * time.Hour)},
		{eventID: events[9].id, studentID: studentIDs[2], attended: true, createdAt: events[9].startsAt.Add(-36 * time.Hour)},
		{eventID: certificateSamples[0].id, studentID: studentIDs[0], attended: true, createdAt: certificateSamples[0].startsAt.Add(-24 * time.Hour), qrAttendedAt: &qrCheckIn},
		{eventID: certificateSamples[1].id, studentID: studentIDs[0], createdAt: certificateSamples[1].startsAt.Add(-24 * time.Hour)},
	}
	for _, item := range registrations {
		if _, err := tx.Exec(ctx,
			"INSERT INTO registrations (event_id,student_id,status,attended,created_at,updated_at,qr_attended_at) "+
				"VALUES ($1,$2,'active',$3,$4,COALESCE($5::timestamptz,$4::timestamptz),$5) ON CONFLICT DO NOTHING",
			item.eventID, item.studentID, item.attended, item.createdAt, item.qrAttendedAt,
		); err != nil {
			return fmt.Errorf("seed demo event registration: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit demo data: %w", err)
	}
	return nil
}

func ensureOrganization(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	var id string
	err := tx.QueryRow(ctx,
		"INSERT INTO organizations (name) VALUES ($1) ON CONFLICT DO NOTHING RETURNING id::text",
		name,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx,
			"SELECT id::text FROM organizations WHERE lower(name)=lower($1) FOR UPDATE",
			name,
		).Scan(&id)
	}
	if err != nil {
		return "", fmt.Errorf("ensure demo organization: %w", err)
	}
	return id, nil
}

func ensureGroup(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	var id string
	err := tx.QueryRow(ctx,
		"INSERT INTO student_groups (name) VALUES ($1) ON CONFLICT DO NOTHING RETURNING id::text",
		name,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx,
			"SELECT id::text FROM student_groups WHERE lower(name)=lower($1) FOR UPDATE",
			name,
		).Scan(&id)
	}
	if err != nil {
		return "", fmt.Errorf("ensure demo student group %q: %w", name, err)
	}
	return id, nil
}

func ensureUser(ctx context.Context, tx pgx.Tx, spec userSpec, passwordHash string) (string, error) {
	var id, role string
	err := tx.QueryRow(ctx,
		"SELECT id::text,role FROM users WHERE lower(email)=lower($1) FOR UPDATE",
		spec.email,
	).Scan(&id, &role)
	if err == nil {
		if role != spec.role {
			return "", fmt.Errorf("demo account %s already exists with role %s, expected %s", spec.email, role, spec.role)
		}
		var groupName, groupID, organizationID any
		if spec.groupName != "" {
			groupName = spec.groupName
			groupID = spec.groupID
		}
		if spec.orgID != "" {
			organizationID = spec.orgID
		}
		if _, err := tx.Exec(ctx,
			"UPDATE users SET full_name=$2,password_hash=$3,student_group=$4,student_group_id=$5,"+
				"organization_id=$6,updated_at=clock_timestamp() WHERE id=$1",
			id, spec.fullName, passwordHash, groupName, groupID, organizationID,
		); err != nil {
			return "", fmt.Errorf("refresh demo account %s: %w", spec.email, err)
		}
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("find demo account %s: %w", spec.email, err)
	}

	var groupName, groupID, organizationID any
	if spec.groupName != "" {
		groupName = spec.groupName
		groupID = spec.groupID
	}
	if spec.orgID != "" {
		organizationID = spec.orgID
	}
	if err := tx.QueryRow(ctx,
		"INSERT INTO users (full_name,student_group,student_group_id,organization_id,email,password_hash,role) "+
			"VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id::text",
		spec.fullName, groupName, groupID, organizationID, spec.email, passwordHash, spec.role,
	).Scan(&id); err != nil {
		return "", fmt.Errorf("create demo account %s: %w", spec.email, err)
	}
	return id, nil
}

func ensureCuratorAssignment(ctx context.Context, tx pgx.Tx, curatorID, groupID, adminID string) error {
	if _, err := tx.Exec(ctx,
		"INSERT INTO curator_group_assignments (curator_id,student_group_id,assigned_by_admin_id) "+
			"VALUES ($1,$2,$3) ON CONFLICT DO NOTHING",
		curatorID, groupID, adminID,
	); err != nil {
		return fmt.Errorf("assign demo curator to demo group: %w", err)
	}
	var assignedCuratorID string
	if err := tx.QueryRow(ctx,
		"SELECT curator_id::text FROM curator_group_assignments WHERE student_group_id=$1",
		groupID,
	).Scan(&assignedCuratorID); err != nil {
		return fmt.Errorf("verify demo curator assignment: %w", err)
	}
	if assignedCuratorID != curatorID {
		return fmt.Errorf("demo group %s is already assigned to another curator", groupID)
	}
	return nil
}

func insertEvent(ctx context.Context, tx pgx.Tx, organizerID string, item eventSpec) error {
	_, err := tx.Exec(ctx,
		"INSERT INTO events (id,organizer_id,title,description,category,location,poster_key,starts_at,ends_at,capacity,status) "+
			"VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,0),$11) "+
			"ON CONFLICT (id) DO NOTHING",
		item.id, organizerID, item.title, item.description, item.category, item.location,
		item.posterKey, item.startsAt, item.endsAt, item.capacity, item.status,
	)
	if err != nil {
		return fmt.Errorf("insert demo event %q: %w", item.title, err)
	}
	return nil
}

func buildEvents(now time.Time) []eventSpec {
	at := func(dayOffset, hour, minute int) time.Time {
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return day.AddDate(0, 0, dayOffset).Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	}
	return []eventSpec{
		{
			id: "d3000000-0000-4000-8000-000000000001", title: "Хакатон «Умный кампус»",
			description: "Команды за один день разработают прототип сервиса для колледжа: от идеи и схемы интерфейса до работающего макета. В конце — короткие презентации проектов и голосование участников.",
			category:    "educational", location: "Лаборатория 302", posterKey: "lab",
			startsAt: at(2, 10, 0), endsAt: at(2, 16, 0), capacity: 45, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000002", title: "Кубок колледжа по баскетболу 3×3",
			description: "Командный турнир между учебными группами. Матчи пройдут в коротком формате, а зрители смогут поддержать свою команду с трибун.",
			category:    "sports", location: "Спортивный зал", posterKey: "court",
			startsAt: at(4, 15, 0), endsAt: at(4, 18, 0), capacity: 60, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000003", title: "Фестиваль короткометражного кино",
			description: "Подборка студенческих фильмов, разговор с авторами о сценарии и монтаже и открытое голосование за приз зрительских симпатий.",
			category:    "cultural", location: "Актовый зал", posterKey: "cinema",
			startsAt: at(6, 17, 0), endsAt: at(6, 19, 0), capacity: 100, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000004", title: "Карьерная мастерская «Резюме без опыта»",
			description: "Разберём структуру первого резюме, научимся описывать учебные проекты и подготовимся к типовым вопросам на собеседовании.",
			category:    "career", location: "Медиатека", posterKey: "career",
			startsAt: at(8, 14, 0), endsAt: at(8, 16, 0), capacity: 35, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000005", title: "Практикум «Создай Telegram-бота»",
			description: "Познакомимся с обработкой команд, кнопками и хранением состояния. Участники соберут простого бота и проверят его на тестовых сценариях.",
			category:    "educational", location: "Компьютерный класс 214", posterKey: "portfolio",
			startsAt: at(10, 13, 0), endsAt: at(10, 16, 0), capacity: 30, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000006", title: "Экскурсия в IT-компанию",
			description: "Знакомство с командами разработки, тестирования и аналитики. Участники увидят, как устроен рабочий процесс, и смогут задать вопросы специалистам.",
			category:    "career", location: "Сбор у главного входа", posterKey: "career",
			startsAt: at(12, 11, 0), endsAt: at(12, 14, 0), capacity: 25, status: "pending",
		},
		{
			id: "d3000000-0000-4000-8000-000000000007", title: "Квест первокурсника",
			description: "Командный маршрут по кампусу с задачами на логику, внимательность и знакомство с учебными пространствами.",
			category:    "cultural", location: "Главный холл", posterKey: "photo",
			startsAt: at(14, 12, 0), endsAt: at(14, 14, 0), capacity: 80, status: "draft",
		},
		{
			id: "d3000000-0000-4000-8000-000000000008", title: "Встреча выпускников: как устроен первый год работы",
			description: "Выпускники расскажут о первых задачах после колледжа, поиске работы и навыках, которые пригодились на старте карьеры.",
			category:    "career", location: "Медиатека", posterKey: "portfolio",
			startsAt: at(16, 16, 0), endsAt: at(16, 18, 0), capacity: 50, status: "rejected",
		},
		{
			id: "d3000000-0000-4000-8000-000000000009", title: "День презентаций учебных проектов",
			description: "Студенты представили проекты по информационным системам, дизайну и цифровым сервисам. После выступлений прошла общая дискуссия и обмен обратной связью.",
			category:    "educational", location: "Актовый зал", posterKey: "portfolio",
			startsAt: at(-3, 10, 0), endsAt: at(-3, 13, 0), capacity: 70, status: "approved",
		},
		{
			id: "d3000000-0000-4000-8000-000000000010", title: "Открытая тренировка по баскетболу",
			description: "Тренировка для начинающих и опытных игроков: разминка, упражнения на передачу и бросок, затем короткая товарищеская игра.",
			category:    "sports", location: "Спортивный зал", posterKey: "court",
			startsAt: at(-8, 16, 0), endsAt: at(-8, 18, 0), capacity: 40, status: "approved",
		},
	}
}
