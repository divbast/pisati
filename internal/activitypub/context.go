// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

// documentContext is the @context of every document Encode writes: the
// ActivityStreams and security vocabularies, and one object naming each
// extension term the documents use, with the definitions Mastodon and
// GoToSocial give them, and FEP-044f's QuoteRequest, the type a rejected
// quote request carries.
const documentContext = `["https://www.w3.org/ns/activitystreams","https://w3id.org/security/v1",{` +
	`"toot":"http://joinmastodon.org/ns#",` +
	`"discoverable":"toot:discoverable",` +
	`"indexable":"toot:indexable",` +
	`"attributionDomains":{"@id":"toot:attributionDomains","@container":"@set"},` +
	`"schema":"http://schema.org#",` +
	`"PropertyValue":"schema:PropertyValue",` +
	`"value":"schema:value",` +
	`"manuallyApprovesFollowers":"as:manuallyApprovesFollowers",` +
	`"Hashtag":"as:Hashtag",` +
	`"sensitive":"as:sensitive",` +
	`"gts":"https://gotosocial.org/ns#",` +
	`"interactionPolicy":{"@id":"gts:interactionPolicy","@type":"@id"},` +
	`"canQuote":{"@id":"gts:canQuote","@type":"@id"},` +
	`"automaticApproval":{"@id":"gts:automaticApproval","@type":"@id"},` +
	`"manualApproval":{"@id":"gts:manualApproval","@type":"@id"},` +
	`"QuoteRequest":"https://w3id.org/fep/044f#QuoteRequest",` +
	`"webfinger":"https://purl.archive.org/socialweb/webfinger#webfinger"}]`
