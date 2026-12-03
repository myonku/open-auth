// Package appdirectory consumes the application directory into a business database.
package appdirectory

import (
	"time"

	"github.com/google/uuid"
)

type DirectoryPolicy struct {
	Preset        string `json:"preset"`
	Permission    string `json:"permission"`
	LocalAccounts string `json:"local_accounts"`
}

type DirectoryStatus struct {
	DirectoryPolicy
	Registration uuid.UUID  `json:"registration_id"`
	State        string     `json:"registration_state"`
	ScopeVersion uint64     `json:"scope_version,string"`
	Epoch        uuid.UUID  `json:"epoch"`
	Recovery     uint64     `json:"recovery_generation,string"`
	Ready        bool       `json:"ready"`
	Acked        uint64     `json:"acked_seq,string"`
	Delivered    uint64     `json:"delivered_seq,string"`
	LastAck      *time.Time `json:"last_ack_at,omitempty"`
}

type Organization struct {
	ID     uuid.UUID  `json:"id"`
	Parent *uuid.UUID `json:"parent_id"`
	Kind   string     `json:"kind"`
	Name   string     `json:"name"`
	State  string     `json:"state"`
}

type Identity struct {
	Issuer  string `json:"iss"`
	Subject string `json:"sub"`
}

type PersonStatus struct {
	Identity
	State  string `json:"state"`
	Frozen bool   `json:"frozen"`
}

type Person struct {
	PersonStatus
	DisplayName string `json:"display_name"`
}

type Relation struct {
	ID           uuid.UUID `json:"id"`
	Organization uuid.UUID `json:"organization_id"`
	Kind         string    `json:"kind"`
}

type PersonUpdate struct {
	Identity
	Person    *Person    `json:"person"`
	Relations []Relation `json:"relations"`
}

type Changes struct {
	Organizations []Organization `json:"organizations"`
	People        []PersonUpdate `json:"people"`
}

type Event struct {
	ID  uuid.UUID `json:"event_id"`
	Seq uint64    `json:"seq,string"`
	At  time.Time `json:"committed_at"`
	Changes
}

type SnapshotRelation struct {
	Identity
	Relation
}

type SnapshotItem struct {
	Organization *Organization     `json:"organization,omitempty"`
	Person       *Person           `json:"person,omitempty"`
	Relation     *SnapshotRelation `json:"relation,omitempty"`
}

type DirectoryEpoch struct {
	Epoch uuid.UUID `json:"epoch"`
}

type DirectoryManifest struct {
	DirectoryEpoch
	Watermark uint64    `json:"watermark,string"`
	Pages     uint32    `json:"page_count"`
	Expires   time.Time `json:"expires_at"`
}

type DirectoryPageRequest struct {
	DirectoryEpoch
	Page *uint32 `json:"page"`
}

type DirectoryPage struct {
	DirectoryEpoch
	Page  uint32         `json:"page"`
	Items []SnapshotItem `json:"items"`
}

type DirectoryBatch struct {
	DirectoryEpoch
	Events   []Event `json:"events"`
	Receipt  string  `json:"receipt,omitempty"`
	CaughtUp bool    `json:"caught_up"`
}

type DirectoryAck struct {
	DirectoryEpoch
	Receipt string `json:"receipt"`
}
