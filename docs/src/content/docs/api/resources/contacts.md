---
title: Contacts and companies
description: Manage the people who write in and the companies they belong to.
---

Scopes: `contacts:read` to read, `contacts:write` to change.

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/v1/contacts` | List contacts. Filters: `q`, `company_id` (any of a person's companies; `none` for people without one), `tag`, `blocked`, `external_id` (exact), `field.<key>`. `sort`: `-created` (default), `created`, `name`, `-name`, `-tickets`, `tickets`, `-updated`, `updated` |
| `POST` | `/v1/contacts` | Create a contact |
| `GET` | `/v1/contacts/{id}` | Get a contact |
| `PATCH` | `/v1/contacts/{id}` | Update a contact |
| `DELETE` | `/v1/contacts/{id}` | Delete a contact |
| `GET` | `/v1/contacts/{id}/tickets` | The contact's tickets |
| `GET` | `/v1/tickets/{id}/customer-tickets` | The customer's other tickets, from any of their addresses: those of the ticket's contact, of every contact who wrote in it, and of every contact with one of their addresses (primary, extra, or typed in the chat), never the workspace's mailbox addresses or aliases, and a member's address only when the ticket is filed under it. Not the ticket itself, deleted or merged tickets. Newest first, at most 50, with `total`; each names the contact it is filed under. Needs `tickets:read` too |
| `POST` | `/v1/contacts/bulk` | Label, set a custom field or the company of, or delete many contacts: `ids` (up to 100) or `query` (the list's filters, at most 1000 contacts), with `patch` or `delete: true` |
| `POST` | `/v1/contacts/export` | Download contacts as a CSV file: `ids` (up to 1000) or `query` (the list's filters, at most 50,000 people) |
| `POST` | `/v1/contacts/import/upload` | Upload a CSV file of people (multipart `file`); answers its columns and the mapping guessed from the headers |
| `POST` | `/v1/contacts/imports` | Start importing an uploaded file: `upload_id`, `mapping`, `match_on` (`email` or `external_id`) and `on_match` (`skip`, `fill` or `overwrite`) |
| `GET` | `/v1/contacts/imports`, `/v1/contacts/imports/{id}` | List imports, or follow one: its status, counts and the first rows that failed |
| `POST` | `/v1/contacts/imports/{id}/cancel` | Stop an import; the people it added stay |
| `GET` | `/v1/contacts/{id}/portal` | The contact's customer portal access: `status` (`none`, `invited`, `active`), the last sign-in and the brands an invitation can come from |
| `POST` | `/v1/contacts/message/preview` | Count who a message to many contacts would reach, by `ids` or `query`, and who it leaves out |
| `POST` | `/v1/contacts/message` | Send one message to many contacts, one ticket each with a shared `label` (a signed-in member, not an API key or a connected AI client). Answers `202` with how it stands |
| `GET` | `/v1/contact-messages`, `/v1/contact-messages/{id}` | The latest messages sent to many contacts and how far each got: `state`, `total`, `sent`, `failed` |
| `POST` | `/v1/contact-messages/{id}/cancel` | Stop one that is still sending |
| `POST` | `/v1/contacts/{id}/portal/invite` | Email the contact a 7-day link to choose a portal password, from `brand_id` or the default brand |
| `POST` | `/v1/contacts/portal/invite` | Invite up to 100 contacts by `ids`; answers `{sent, skipped}` with the skipped counted by reason |
| `DELETE` | `/v1/contacts/{id}/portal` | Remove the portal password, sign out portal sessions and close open links |
| `GET`, `POST` | `/v1/companies` | List or create companies. Filters: `q`, `tag`, `external_id` (exact), `field.<key>`. `sort`: `name` (default), `-name`, `created`, `-created`, `contacts`, `-contacts`, `-updated`, `updated` |
| `GET`, `PATCH`, `DELETE` | `/v1/companies/{id}` | Get, update or delete a company |
| `POST` | `/v1/companies/bulk` | Label, set a custom field of, or delete many companies, by `ids` or `query` (`q`, `tag`, `fields`) |

## Objects

```ts
type Contact = {
  id: string;
  email: string | null;
  emails: string[];            // extra addresses beside the primary email
  name: string;
  phone: string;               // the primary number, "" for none
  phones: string[];            // extra numbers beside the primary
  avatar_url: string;
  company: { id: string; name: string; domain: string } | null;   // the primary company
  companies: { id: string; name: string; domain: string }[];      // the other companies beside it
  external_id: string | null;
  notes: string;
  custom: Record<string, unknown>;
  tags: { id: string; name: string; color: LabelColor; group_id: string | null }[];
  fields: Record<string, FieldValue>;
  blocked: boolean;
  ticket_count: number;
  created_at: string;
  updated_at: string;
};

type Company = {
  id: string;
  name: string;
  domain: string;              // the primary domain, "" for none
  domains: string[];           // all of them, the primary first
  external_id: string | null;
  notes: string;
  custom: Record<string, unknown>;
  tags: { id: string; name: string; color: LabelColor; group_id: string | null }[];
  fields: Record<string, FieldValue>;
  contact_count: number;
  created_at: string;
  updated_at: string;
};
```

A contact's email is unique within the workspace, and so is its `external_id`, your own id for the person (set by [verified widget sessions](/guides/live-chat/identity-verification/)). Each of a company's [domains](#several-domains) is unique within the workspace, and so is its `external_id`, your own id for the account. Set it so [verified widget sessions](/guides/live-chat/identity-verification/#send-the-users-company-and-attributes) can link people to the company; `null` clears it. A session that [vouches for the company](/guides/live-chat/identity-verification/#create-and-fill-in-the-company) creates it with this id when none has it.

## Sorting and paging

Every sort pages by key: `next_cursor` holds the last record's value and id, so a record added or deleted while you read the list neither repeats nor skips another. A cursor belongs to the sort it came from; sending it with another sort is `400`. Names sort without regard to case, and records with the same value come in id order.

## Many at once

`POST /v1/contacts/bulk` and `POST /v1/companies/bulk` name their records with `ids` (1 to 100) or with `query`, the list's filters as a body (`q`, `tag`, `external_id`, `fields` as `[{ "key", "op", "value" }]`, and for contacts `company_id` and `blocked`), which acts on at most 1000 records. They take `delete: true` or a `patch`: `add_tags`, `remove_tags`, `fields` (merged, `null` clears a field) and, for contacts, `company_id` (the primary; `null` clears it), `add_company_ids` and `remove_company_ids`. The answer is `{ "updated": n, "deleted": n }`.

A request is all or nothing: an id of another workspace (`404`), a company of another workspace or a value a field refuses (`422`) changes no record. Each record is audited and announced as a single write is. Deleting a contact keeps its tickets, without a contact; deleting a company keeps its people, in the other companies they have.

```bash
curl -X POST https://api.opendesk.sh/v1/contacts/bulk \
  -H "Authorization: Bearer od_live_..." -H "Content-Type: application/json" \
  -d '{ "query": { "tag": "trial", "fields": [{ "key": "plan", "op": "not_set", "value": "" }] }, "patch": { "fields": { "plan": "free" } } }'
```

## Several email addresses

A person who writes from more than one address stays one contact. Besides the primary `email`, a contact has extra addresses in `emails`. Mail from any of them lands on the contact, and a search finds it by any. An address belongs to one contact, primary or extra: adding one that another contact (or this one) already has is `409`.

| Method | Path | |
| --- | --- | --- |
| `POST` | `/v1/contacts/{id}/emails` | `{ "email": "..." }` adds an extra address (`201`, at most 20) |
| `DELETE` | `/v1/contacts/{id}/emails/{email}` | takes an extra address off (the primary changes with `PATCH`) |
| `POST` | `/v1/contacts/{id}/emails/{email}/make-primary` | swaps an extra address with the primary; the old primary becomes an extra |

Each answers with the contact. Blocking a contact blocks every address. Customer-portal sign-in uses the primary address only, so making another address the primary ends the contact's portal sessions.

## Several phone numbers

A person can have a mobile, a direct line and an office number. `phone` is the primary and `phones` holds the others, up to 20. Calls and WhatsApp messages from any of them land on the contact, and a search finds it by any of them, however the number is written: `+32 470 12 34 56`, `0032470123456` and `0470 12 34 56` all match. Two contacts may share a number; a call from it goes to whichever was updated last.

They are fields of the contact, so you set them when you create or update it:

| Write | What happens |
| --- | --- |
| `"add_phones": ["+32 2 555 01 00"]` | adds the numbers the contact doesn't have yet |
| `"remove_phones": ["+32 2 555 01 00"]` | takes them off, the primary too |
| `"phone": "+32 2 555 01 00"`, one of the others | swaps it with the primary |
| `"phone": "+32 9 555 01 00"`, a new one | replaces the primary and keeps the others |
| `"phone": ""` | clears the primary; the first of the others takes its place |
| `"phones": ["+32 2 555 01 00"]` | replaces the whole list beside the primary |

To keep one number in step with your own system, use `add_phones` and `remove_phones`: they leave the numbers your team typed alone. A contact keeps a number once, whatever its spelling. Fewer than 3 digits, more than 50 characters or more than 20 extra numbers is `422`.

```sh
curl -X PATCH https://api.opendesk.sh/v1/contacts/0192f0c4-... \
  -H "Authorization: Bearer od_live_..." \
  -H "Content-Type: application/json" \
  -d '{ "add_phones": ["+32 2 555 01 00"] }'
```

## Several companies

A consultant or a bookkeeper can write in for more than one company. `company` is the primary and `companies` holds the others, up to 20. Tickets, templates and reports use the primary. A filter by company finds people by any of theirs, and a company's `contact_count` counts all its people.

They are fields of the contact, so you set them when you create or update it:

| Write | What happens |
| --- | --- |
| `"add_company_ids": ["0192..."]` | adds the companies the contact isn't in yet; the first company of a contact becomes its primary |
| `"remove_company_ids": ["0192..."]` | takes the contact out of them, the primary too |
| `"company_id": "0192..."`, one of the others | swaps it with the primary |
| `"company_id": "0192..."`, a new one | replaces the primary and keeps the others |
| `"company_id": null` | clears the primary and keeps the others |
| `"company_ids": ["0192..."]` | replaces the whole list beside the primary |

When the primary is cleared, removed or deleted, none of the others takes its place: set `company_id` to say which one is next. To keep one link in step with your own system, use `add_company_ids` and `remove_company_ids`: they leave the companies your team added alone. A company of another workspace, or more than 20 others, is `422`.

```sh
curl -X PATCH https://api.opendesk.sh/v1/contacts/0192f0c4-... \
  -H "Authorization: Bearer od_live_..." \
  -H "Content-Type: application/json" \
  -d '{ "add_company_ids": ["0192f0c8-..."] }'
```

## Several domains

A company can have more than one web domain. `domains` is the whole list with the primary first, and `domain` is the primary, which the logo and the `{{ company.domain }}` variable come from. A search finds the company by any of them. A domain belongs to one company, so setting one another company has is `409`.

| Write | What happens |
| --- | --- |
| `"domains": ["acme.com", "acme.io"]` | replaces the whole list; the first becomes the primary |
| `"domain": "acme.io"`, one of the others | swaps it with the primary |
| `"domain": "acme.dev"`, a new one | replaces the primary and keeps the others |
| `"domain": null` or `""` | clears the primary; the first of the others takes its place |

Send both only with `domain` as the first of `domains`, else the answer is `422`. So is more than 21 domains, and a public email provider such as `gmail.com`.

A new contact with an email address and no company joins the company that has exactly that domain, whether the contact comes from an email, the API or an import. A subdomain does not count, `company_id` always wins (`null` keeps the contact without a company), and contacts you already have are not changed. Chat visitors are not matched, because anyone can type any address in a chat: [send the company](/guides/live-chat/identity-verification/#send-the-users-company-and-attributes) of signed-in users instead.

## Merge two contacts

`POST /v1/contacts/{id}/merge` with `{ "into": "<contact id>" }` merges the contact in the path into another one (admin role). The contact in the path is removed, and its tickets, messages, calls, labels, email addresses and phone numbers move to the one that stays; its addresses and numbers become extra ones there, it joins the other's companies, and its chat widget sessions end. The contact that stays keeps its own name, phone, primary company, external id and primary email, takes the other's where it has none, joins the notes, and merges `custom` and `fields` with its own values winning. It answers with the contact that stays.

A blocked and a not blocked contact (`422`), two contacts with different `external_id` values (`409`), and a result with more than 20 extra addresses, 20 extra phone numbers or 20 other companies (`422`) are refused. A merge cannot be undone.

Writes to contacts and companies take `tags` (replaces), `add_tags`, `remove_tags` and `fields` (merged, `null` clears), with the same rules as tickets. See [Labels and custom fields](/api/resources/labels-fields/).

## Examples

```sh
# Search
curl "https://api.opendesk.sh/v1/contacts?q=ana" -H "Authorization: Bearer od_live_..."

# Create
curl https://api.opendesk.sh/v1/contacts \
  -H "Authorization: Bearer od_live_..." \
  -H "Content-Type: application/json" \
  -d '{ "email": "ana@example.com", "name": "Ana Silva", "custom": { "plan": "pro" } }'

# Block
curl -X PATCH https://api.opendesk.sh/v1/contacts/0192f0c4-... \
  -H "Authorization: Bearer od_live_..." \
  -H "Content-Type: application/json" \
  -d '{ "blocked": true }'
```

## Events

`contact.created`, `contact.updated`, `contact.deleted`, and the same for `company.*`.
