// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

// Request is a write operation on a Micropub endpoint.
//
//sumtype:decl
type Request interface{ request() }

// Limits bounds nesting, submitted values and combined multipart field bytes.
// The caller limits the entire body, including files, before parsing.
type Limits struct {
	MaxDepth, MaxValues int
	MaxFields           int64
}

// Value is one value of a property: a Text or an HTML.
//
//sumtype:decl
type Value interface{ value() }

// Text is a value sent as plain text.
type Text string

// HTML is a value sent as HTML.
type HTML string

func (Text) value() {}
func (HTML) value() {}

// Properties keeps each property's supported values in request order.
type Properties map[string][]Value

// Create separates server commands from post properties.
type Create struct {
	Type     string
	Props    Properties
	Commands map[string][]string
}

// Update distinguishes removing individual values from clearing a property.
type Update struct {
	URL                  string
	Replace, Add, Delete Properties
	DeleteAll            []string
}

// Delete names the item to remove.
type Delete struct{ URL string }

// Undelete names the item to restore.
type Undelete struct{ URL string }

func (Create) request()   {}
func (Update) request()   {}
func (Delete) request()   {}
func (Undelete) request() {}

func removal(action, address string) (Request, error) {
	if address != "" {
		switch action {
		case "delete":
			return Delete{address}, nil
		case "undelete":
			return Undelete{address}, nil
		}
	}
	return nil, invalid()
}
