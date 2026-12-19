// Package support is the canonical text-message persistence boundary.
package support

import (
	"context"
	"time"
)

const RequestsPerMinute = 15

type Message struct {
	FileID        string    `json:"-"`
	MediaType     string    `json:"media_type,omitempty"`
	MediaFileID   string    `json:"media_file_id,omitempty"`
	MediaFileName string    `json:"media_file_name,omitempty"`
	MediaFileSize int64     `json:"media_file_size,omitempty"`
	ID            int64     `json:"id"`
	TicketID      string    `json:"ticket_id"`
	SenderType    string    `json:"sender_type"`
	SenderID      string    `json:"sender_id"`
	SenderName    string    `json:"sender_name"`
	Text          string    `json:"text"`
	CreatedAt     time.Time `json:"created_at"`
}
type Command struct{ RequestID, TicketID, Text string }
type Store interface {
	Send(context.Context, Command) (Message, error)
	Messages(context.Context, string, int64) ([]Message, bool, error)
	State(context.Context) (State, error)
	Read(context.Context, int64) error
	Queue(context.Context, QueueQuery) (QueuePage, error)
	ReadTicket(context.Context, string, int64) error
	CloseTicket(context.Context, string) error
	ClaimTicket(context.Context, string, bool) error
	Templates(context.Context) ([]Template, error)
	CreateTemplate(context.Context, string, string) error
	DeleteTemplate(context.Context, int, string) error
	SendFile(context.Context, Command, FileInput, int64, func(context.Context) (FileInput, error), func(context.Context, File) error) (Message, error)
	File(context.Context, string) (File, error)
	CollectFiles(context.Context, func(context.Context, File) error) (int, error)
}

type State struct {
	UnreadCount     int64  `json:"unread_count"`
	LatestMessageID int64  `json:"latest_message_id"`
	LastMessage     string `json:"last_message"`
	LastSenderType  string `json:"last_sender_type"`
	TicketStatus    string `json:"ticket_status"`
	TicketID        string `json:"ticket_id"`
}

// Queue matches the existing staff inbox contract; counters are per staff viewer.
type QueueQuery struct {
	Status, Query    string
	Offset           int
	Waiting, Summary bool
}
type Ticket struct {
	AssignedAdminID int       `json:"assigned_admin_id"`
	ID              string    `json:"id"`
	UserID          string    `json:"user_id"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	LastMessage     string    `json:"last_message"`
	LastSenderType  string    `json:"last_sender_type"`
	UnreadCount     int64     `json:"unread_count"`
}
type QueuePage struct {
	Tickets                       []Ticket
	Total, OpenCount, UnreadCount int64
}

type Template struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Revision  string    `json:"revision"`
}

// FileInput is server-detected metadata; submitted raw bytes are charged before normalization.
type FileInput struct {
	Name, MIME, Hash string
	Size             int64
}
type File struct {
	ID, Owner, Key, Name, MIME, Hash string
	Size                             int64
}
