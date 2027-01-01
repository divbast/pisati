// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "github.com/pisati-platform/pisati/internal/crypto"

// TOTPField is where each account's TOTP key is kept: users.totp_secret,
// sealed with the keyring for the account's row, so that a key opens only
// there.
func TOTPField() crypto.Field {
	return crypto.Field{Table: "users", IDColumn: "id", Column: "totp_secret"}
}

// FlowField is where each flow's state is kept: flows.payload, sealed with
// the keyring for the flow's row, so that a state opens only there.
func FlowField() crypto.Field {
	return crypto.Field{Table: "flows", IDColumn: "id", Column: "payload"}
}

// ThrottleKeyField is where the sign-in throttle's key is kept:
// throttle_key.sealed, sealed with the keyring for its one row.
func ThrottleKeyField() crypto.Field {
	return crypto.Field{Table: "throttle_key", IDColumn: "id", Column: "sealed"}
}

// PepperField is where the pepper every password hash is made under is
// kept: password_pepper.sealed, sealed with the keyring for its one row.
func PepperField() crypto.Field {
	return crypto.Field{Table: "password_pepper", IDColumn: "id", Column: "sealed"}
}

// LogKeyField is where the key every account's security log is chained
// under is kept: security_log_key.sealed, sealed with the keyring for its
// one row.
func LogKeyField() crypto.Field {
	return crypto.Field{Table: "security_log_key", IDColumn: "id", Column: "sealed"}
}

// FederationKeyField is where each local actor's private key is kept:
// local_actors.private_key, sealed with the keyring for the actor's row,
// so that a key opens only there. It is opened to sign, and nowhere else.
func FederationKeyField() crypto.Field {
	return crypto.Field{Table: "local_actors", IDColumn: "id", Column: "private_key"}
}

// MailKeyField is where the key mail's lookups and unsubscribe links are
// made under is kept: mail_key.sealed, sealed with the keyring for its
// one row.
func MailKeyField() crypto.Field {
	return crypto.Field{Table: "mail_key", IDColumn: "id", Column: "sealed"}
}

// AccountAddressField is where each account's confirmed address is kept:
// account_addresses.address, sealed with the keyring for the account's
// row.
func AccountAddressField() crypto.Field {
	return crypto.Field{Table: "account_addresses", IDColumn: "user_id", Column: "address"}
}

// NewAddressField is where the address an account's address change moves
// to is kept: address_changes.new_address, sealed with the keyring for
// the change's row.
func NewAddressField() crypto.Field {
	return crypto.Field{Table: "address_changes", IDColumn: "id", Column: "new_address"}
}

// OldAddressField is where the address an account's address change moves
// from is kept: address_changes.old_address, sealed with the keyring for
// the change's row.
func OldAddressField() crypto.Field {
	return crypto.Field{Table: "address_changes", IDColumn: "id", Column: "old_address"}
}

// SubscriberAddressField is where each subscriber's address is kept:
// subscribers.address, sealed with the keyring for the subscriber's row;
// NULL for a member, whose mail goes to the account's address.
func SubscriberAddressField() crypto.Field {
	return crypto.Field{Table: "subscribers", IDColumn: "id", Column: "address"}
}

// ReplyToField is where each blog's reply-to address is kept:
// blog_reply_to.address, sealed with the keyring for the blog's row.
func ReplyToField() crypto.Field {
	return crypto.Field{Table: "blog_reply_to", IDColumn: "blog_id", Column: "address"}
}

// SealedFields returns every field Pisati seals with the keyring, a new
// list on each call: what crypto.NewReencrypter re-seals after a
// rotation, and what crypto.OpenKeyring looks in before it makes data
// keys for a database that has none.
func SealedFields() []crypto.Field {
	return []crypto.Field{
		TOTPField(), FlowField(), ThrottleKeyField(), PepperField(), LogKeyField(), FederationKeyField(), MailKeyField(),
		AccountAddressField(), NewAddressField(), OldAddressField(), SubscriberAddressField(), ReplyToField(),
	}
}
