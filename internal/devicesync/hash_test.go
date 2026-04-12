package devicesync

import (
	"database/sql"
	"testing"

	"github.com/MrTugen/turnstile-edge/internal/db"
)

// Golden hashes captured from the Node.js implementation to guarantee
// byte-identical output across the JS → Go migration.
func TestParticipantSyncHashGolden(t *testing.T) {
	tests := []struct {
		name string
		p    *db.Participant
		want string
	}{
		{
			name: "normal participant",
			// JS input: {"id":42,"name":"Ola Nordmann","rfid":"aabbccdd","stop":0}
			p: &db.Participant{
				CheckinID: 42,
				FirstName: "Ola",
				LastName:  "Nordmann",
				RFID:      sql.NullString{String: "aabbccdd", Valid: true},
				Stop:      0,
			},
			want: "171bd8cc5e876dbe417ff13585d499ad92808d53",
		},
		{
			name: "null rfid, empty last name, stop=1",
			// JS input: {"id":7,"name":"Kari","rfid":null,"stop":1}
			p: &db.Participant{
				CheckinID: 7,
				FirstName: "Kari",
				LastName:  "",
				RFID:      sql.NullString{Valid: false},
				Stop:      1,
			},
			want: "8cee54c97bd307ae96201078047e27dcc0078fd5",
		},
		{
			name: "unicode name (Norwegian characters)",
			// JS input: {"id":100,"name":"Bjørn Ødegård","rfid":"0011223344556677","stop":0}
			p: &db.Participant{
				CheckinID: 100,
				FirstName: "Bjørn",
				LastName:  "Ødegård",
				RFID:      sql.NullString{String: "0011223344556677", Valid: true},
				Stop:      0,
			},
			want: "e133bf6d284a805684f830d9eac10df8d533332c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParticipantSyncHash(tt.p)
			if got != tt.want {
				t.Errorf("ParticipantSyncHash() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFullName(t *testing.T) {
	tests := []struct {
		first, last, want string
	}{
		{"Ola", "Nordmann", "Ola Nordmann"},
		{"Kari", "", "Kari"},
		{"", "Test", "Test"},
		{"  ", "  ", ""},
	}
	for _, tt := range tests {
		got := fullName(tt.first, tt.last)
		if got != tt.want {
			t.Errorf("fullName(%q, %q) = %q, want %q", tt.first, tt.last, got, tt.want)
		}
	}
}
