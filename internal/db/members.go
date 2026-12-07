package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-sqlite3"
)

type Member struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Preferences
	CreatedAt    time.Time `json:"createdAt"`
	SelectionKey string    `json:"-"`
}

type Preferences struct {
	Palette      string `json:"palette"`
	Appearance   string `json:"appearance"`
	FontSize     string `json:"fontSize"`
	Density      string `json:"density"`
	Language     string `json:"language"`
	AvatarColour string `json:"avatarColour"`
}

var Palettes = []string{"fresh-mint", "ocean-blue", "soft-lavender", "graphite", "cherry-blossom"}

// CanonicalPalette maps retired identifiers while retaining validation of unknown values.
func CanonicalPalette(palette string) string {
	switch palette {
	case "peach-blossom", "warm-sand", "forest-green", "coral-sunset":
		return "fresh-mint"
	case "fresh-mint", "ocean-blue", "soft-lavender", "graphite", "cherry-blossom":
		return palette
	default:
		return "ocean-blue"
	}
}

func (m Member) Initials() string {
	words := strings.Fields(m.Name)
	if len(words) == 0 {
		return ""
	}
	first, _ := utf8.DecodeRuneInString(words[0])
	if len(words) == 1 {
		return strings.ToUpper(string(first))
	}
	last, _ := utf8.DecodeRuneInString(words[len(words)-1])
	return strings.ToUpper(string([]rune{first, last}))
}

var Appearances = []string{"system", "light", "dark"}
var FontSizes = []string{"normal", "small", "large"}
var Densities = []string{"comfortable", "compact"}
var Languages = []string{"en", "vi"}

func (p Preferences) Valid() bool {
	colour, ok := strings.CutPrefix(p.AvatarColour, "#")
	if !ok || len(colour) != 6 {
		return false
	}
	var rgb [3]byte
	_, err := hex.Decode(rgb[:], []byte(colour))
	return slices.Contains(Palettes, p.Palette) && slices.Contains(Appearances, p.Appearance) &&
		slices.Contains(FontSizes, p.FontSize) && slices.Contains(Densities, p.Density) && slices.Contains(Languages, p.Language) &&
		err == nil
}

var (
	ErrMemberName      = errors.New("invalid member name")
	ErrDuplicateMember = errors.New("duplicate member name")
	ErrStaleMember     = errors.New("stale member selection")
)

func memberName(value string) (string, string, error) {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) {
		return "", "", ErrMemberName
	}
	name := strings.Join(strings.Fields(value), " ")
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return "", "", ErrMemberName
	}
	return name, strings.ToLower(name), nil
}

const memberColumns = "id, name, palette, appearance, font_size, density, language, avatar_colour, created_at, selection_key"

func scanMember(row interface{ Scan(...any) error }) (Member, error) {
	var m Member
	err := row.Scan(&m.ID, &m.Name, &m.Palette, &m.Appearance, &m.FontSize, &m.Density, &m.Language, &m.AvatarColour, &m.CreatedAt, &m.SelectionKey)
	m.Palette = CanonicalPalette(m.Palette)
	return m, err
}

func (d *DB) Members() ([]Member, error) {
	return readMembers(d.conn)
}

func readMembers(source interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]Member, error) {
	rows, err := source.Query("SELECT " + memberColumns + " FROM family_members ORDER BY name_key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []Member
	for rows.Next() {
		m, err := scanMember(rows)
		if err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func (d *DB) MemberBySelection(key string) (Member, error) {
	return scanMember(d.conn.QueryRow("SELECT "+memberColumns+" FROM family_members WHERE selection_key=?", key))
}

func (d *DB) MemberByID(id int64) (Member, error) {
	return scanMember(d.conn.QueryRow("SELECT "+memberColumns+" FROM family_members WHERE id=?", id))
}

func (d *DB) CreateMember(value, language string) (Member, error) {
	name, key, err := memberName(value)
	if err != nil {
		return Member{}, err
	}
	m, err := scanMember(d.conn.QueryRow(`
		INSERT INTO family_members (name, name_key, selection_key, palette, appearance, font_size, density, language, avatar_colour)
		VALUES (?, ?, ?, 'ocean-blue', 'system', 'normal', 'compact', ?, '#175B9C')
		RETURNING `+memberColumns, name, key, rand.Text(), language))
	return m, memberWriteError(err)
}

func (d *DB) SaveProfile(m Member, value, language, palette string) error {
	name, key, err := memberName(value)
	if err != nil {
		return err
	}
	return memberWriteError(d.conn.QueryRow(`
  UPDATE family_members SET name=?, name_key=?, language=?, palette=? WHERE selection_key=? RETURNING id
 `, name, key, language, palette, m.SelectionKey).Scan(&m.ID))
}

func (d *DB) RenameMember(m Member, value string) error {
	name, key, err := memberName(value)
	if err != nil {
		return err
	}
	return memberWriteError(d.conn.QueryRow("UPDATE family_members SET name=?, name_key=? WHERE selection_key=? RETURNING id", name, key, m.SelectionKey).Scan(&m.ID))
}

func (d *DB) SavePreferences(m Member, p Preferences) error {
	return memberWriteError(d.conn.QueryRow(`
		UPDATE family_members SET palette=?, appearance=?, font_size=?, density=?, language=?, avatar_colour=? WHERE selection_key=? RETURNING id
	`, p.Palette, p.Appearance, p.FontSize, p.Density, p.Language, p.AvatarColour, m.SelectionKey).Scan(&m.ID))
}

func (d *DB) SaveLanguage(m Member, language string) error {
	return memberWriteError(d.conn.QueryRow("UPDATE family_members SET language=? WHERE selection_key=? RETURNING id", language, m.SelectionKey).Scan(&m.ID))
}

func checkMember(tx *sql.Tx, m Member) error {
	var id int64
	return memberWriteError(tx.QueryRow("SELECT id FROM family_members WHERE id=? AND selection_key=?", m.ID, m.SelectionKey).Scan(&id))
}

func memberWriteError(err error) error {
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique {
		return ErrDuplicateMember
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrStaleMember
	}
	return err
}
