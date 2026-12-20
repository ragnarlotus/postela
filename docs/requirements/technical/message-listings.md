# Message and conversation listings

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM006 — Server-side filtering, sorting, and paginated individual-message listings](#rtrm006--server-side-filtering-sorting-and-paginated-individual-message-listings)
- [RTRM007 — Grouped conversation structure and folder-local quick filters](#rtrm007--grouped-conversation-structure-and-folder-local-quick-filters)

## Technical requirements

### Individual-message listing, filtering, and pagination

#### RTRM006 — Server-side filtering, sorting, and paginated individual-message listings

When the effective `thread_view` preference is `false`, or conversation grouping is unavailable, Postela must retrieve **individual-message** folder listings using the server's IMAP search and sorting facilities wherever supported. **Filtering precedes sorting, and sorting precedes pagination.** Apply `[pagination].max_number_pages` under `RTGS004` to the accessible page range for both explicit page retrieval and automatic refresh. Preserve actual result counts; report the accessible page count, and clamp requests exceeding that count to the last accessible page. The backend must not download all messages or all their metadata merely to construct a page.

**Folder listing request (required parameters):** The common `get_folder_messages` operation requires `params.path` (the full IMAP folder path, string) and `params.page` (the requested page, integer, using one-based page numbering). Other listing parameters are optional; when omitted, use the effective user preferences and apply no quick filters.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1
  }
}
```

**Optional pagination and sorting parameters:** `params.page_size` and `params.sort` are independent optional temporary overrides. `page_size` uses the existing integer page-size bounds under RTGS004; `sort` uses the existing object structure with `by` and `direction` under RTGS006. If omitted, use the corresponding effective user preference. If supplied, validate and apply the value to the requested listing without modifying stored preferences. Automatic refreshes retain these values while that listing remains active.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1,
    "page_size": 50,
    "sort": {
      "by": "date",
      "direction": "desc"
    }
  }
}
```

**Folder selection and effective options:**

1. Select or examine the requested selectable mailbox using a non-persistent, on-demand IMAP connection. Obtain its current `UIDVALIDITY` and validate it against any cached UID results for that folder.
2. Determine the effective `page_size` and `sort` from `RTGS`, subject to valid temporary request overrides. Changing the listing's sorting or quick filters must not modify stored `user_preferences`.
3. Consult the account's existing IMAP capability cache under `RTCA`; do not issue a fresh `CAPABILITY` before every page request solely for this purpose.
4. Expose the effective available sorting criteria, direction, and any fallback to the client through the agreed capability and response contract, without exposing raw IMAP extension names as product-level features.

**Optional quick-filter request parameter:** `params.filters` is an optional object containing the independent optional boolean properties `unread` and `flagged`, each defaulting to `false`. Omitting `filters` applies no quick filters. When both properties are `true`, apply the approved AND semantics. Automatic refreshes retain the active listing's filters. This contract applies to both individual-message and grouped-conversation listings.

```json
{
  "type": "request",
  "operation": "get_folder_messages",
  "params": {
    "path": "INBOX",
    "page": 1,
    "filters": {
      "unread": true,
      "flagged": true
    }
  }
}
```

**Folder-local quick filters:**

- No quick filter: use the equivalent of IMAP `ALL`.
- Unread: use IMAP `UNSEEN`.
- Flagged: use IMAP `FLAGGED`.
- Unread **and** flagged: combine the IMAP search keys with **AND** semantics (`UNSEEN FLAGGED`).
- Apply these criteria **only to the selected mailbox**, never to its descendants or to related messages in other folders, irrespective of `thread_multifolder`.
- Supply the search criteria directly to `SORT` when sorting is available; otherwise use `UID SEARCH`. Do not fetch complete messages or evaluate these filters against downloaded message bodies.

**Server-side sorting and pagination strategy:**

1. **`CONTEXT=SORT` available:** prefer extended `UID SORT` with `RETURN (PARTIAL start:end)`, passing the sorting criteria and IMAP search keys in the same operation. Retrieve only the UID interval for the requested page from the server; no Postela ordered-UID result cache is required for this strategy.
2. **`SORT` available without `CONTEXT=SORT`:** use `UID SORT` with the applicable search keys so the server performs both filtering and sorting. This returns the complete ordered UID result; Postela extracts the requested page's UID range. Reuse the session's ordered-UID cache as defined below.
3. **No usable `SORT`:** apply quick filters with `UID SEARCH`, paginate the server-provided results, and **do not sort locally**. Inform the client that the requested sorting is unavailable. In particular, do not retrieve an entire folder's metadata to emulate sorting.
4. `ESORT` by itself does **not** establish support for `PARTIAL` on sorted results; choose the partial sorted-result strategy only when the required capability is actually available.
5. Apply the previously agreed sorting fallbacks: if `sender_name` is unavailable, prefer `sender_email` with the same direction; for other unavailable criteria, prefer date descending and then another server-supported criterion if applicable. If no usable sorting criterion exists, use the unsorted server-provided results. Preserve the saved preference during any temporary fallback.
6. A page must always be determined from the **entire matching result in the effective order**, not by sorting only the messages fetched for that page. If the selected criteria return no UIDs, return an empty page rather than making an invalid `FETCH` request.

**Native sorting criteria:** For both individual-message and grouped-conversation folder listings, map `date` to IMAP `DATE`, `sender_email` to `FROM`, and `subject` to `SUBJECT` when `SORT` is available. Expose `sender_name` using `DISPLAYFROM` only when both `SORT` and `SORT=DISPLAY` are advertised. Under RFC 5256, `FROM` sorts the first From address's mailbox (local part), not the full email address including its domain. This explicitly accepted limitation applies to the folder-list `sender_email` criterion; retain the native server ordering and do not fetch the complete folder metadata to emulate full-address ordering. Advanced-search sorting under RTRM014 continues to use the complete sender email address. Preserve the existing preference identifiers and fallback semantics.

**Ordered-UID cache (only for the `UID SORT` fallback):**

- Maintain **at most one ordered-UID cache per authenticated session**, independent of other sessions of the same account. Store UIDs as `[]uint32`, not message bodies, metadata, or a persistent message index.
- The cache represents a specific mailbox, its `UIDVALIDITY`, effective sorting criterion and direction, and active quick-filter combination. Replace it when the session requests a different mailbox, sorting, or filtering; do not reuse UID results for a different query.
- Use the administrator-configurable capacity defined in `RTGS007`, defaulting to automatic sizing under `RTCA007`. If a `UID SORT` result exceeds that limit, resolve the current page from the full returned UID list and then discard it **without retaining a truncated cache**. Later pages within the configured pagination limit must remain accessible and may require repeating `UID SORT`.
- Invalidate the affected session caches on relevant IMAP notifications, including message arrival, expunge or movement, changes that can affect filtering or ordering, and a changed `UIDVALIDITY`. Do not invalidate unrelated account sessions' caches unless their cached results are also affected.
- **Regenerate only on demand:** invalidation does not immediately launch another `UID SORT`. Rebuild the applicable cache the next time that session requests a listing.
- Keep the cache across transient WebSocket reconnections while the backend session remains valid. Release it immediately on logout or any session invalidation, including reconnection-period expiration and backend restart. Follow the existing session lifecycle; no additional persistent IMAP connection is introduced.

**Individual-message list delivery:** The common `get_folder_messages` operation requests a paginated folder listing; the backend selects individual-message or grouped-conversation delivery according to effective `thread_view` and capabilities. Explicit individual-message retrieval returns `result.type: "success"` and `result.data` with `mode: "message_list"` plus the established listing data. Automatic refresh retains `type: "message_list"` with its existing `data` schema, without the extra mode field. Explicit failures use `result.type: "error"` with the corresponding code.

**Common folder-list pagination response:** Both `message_list` and `thread_list` include `data.pagination` with `page` (effective returned page), `page_size` (effective page size), `total_items` (actual total matching messages or conversations, according to listing mode), and `total_pages` (number of accessible pages subject to the administrator's page-count limit under RTGS004). Use this same structure for explicit retrieval and automatic refresh under RTSN009.

```json
{
  "pagination": {
    "page": 2,
    "page_size": 50,
    "total_items": 7450,
    "total_pages": 100
  }
}
```

**Folder-list page bounds and empty results:** For both individual-message and grouped-conversation listings, clamp integer page requests below 1 to page 1 and requests above the last accessible page to that last page. Keep requests within the accessible range unchanged. If no results match, return page 1 with an empty list, `total_items: 0`, and `total_pages: 0`. Always report the effective page and page size. Apply these rules to explicit retrieval and automatic refresh, consistently with the advanced-search page-bound behavior in RTRM014.

**Common folder identity in listing responses:** Both `message_list` and `thread_list` include `data.path` (the full IMAP folder path) and `data.uidvalidity` (the current UIDVALIDITY of that folder). Each individual message or conversation representative is identified by its own `uid`, without repeating the shared folder path or UIDVALIDITY in every entry.

**Common effective sorting and quick filters in listing responses:** Both `message_list` and `thread_list` always include `data.sort` and `data.filters`. The `sort` object uses `by` and `direction`, reflecting the ordering actually applied, or is `null` when no configurable sorting criterion is available. The `filters` object always includes both boolean properties `unread` and `flagged`, reflecting the active quick filters, including when both are false. This identifies the effective listing context for explicit retrieval and automatic refresh under RTSN009 without modifying stored preferences.

```json
{
  "sort": {
    "by": "date",
    "direction": "desc"
  },
  "filters": {
    "unread": false,
    "flagged": true
  }
}
```

**Individual-message entry structure:** Each entry in the `data.messages` array of `message_list` uses the JSON structure below. Reuse the same message metadata for grouped-conversation representatives under RTRM007 and advanced-search entries under RTRM014 (with their separately required identity and conversation fields). `size` is the complete message size in bytes; `flags` includes the boolean fields `read`, `answered`, `flagged`, and `draft`; `has_attachments` indicates downloadable attachments. Do not include recipients, body previews, or attachment metadata in these listing entries.

```json
{
  "uid": 12583,
  "subject": "Reunión de proyecto",
  "from": {
    "name": "Pedro García",
    "email": "pedro@example.com"
  },
  "date_sent": "2026-12-12T10:30:00+01:00",
  "date_received": "2026-12-12T10:30:05+01:00",
  "size": 24580,
  "flags": {
    "read": true,
    "answered": false,
    "flagged": true,
    "draft": false
  },
  "has_attachments": true
}
```

**Unavailable message metadata:** Preserve the same JSON entry structure in individual-message listings, grouped-conversation representatives, and advanced-search results. Use `null` for absent or uninterpretable subject, sender name, sender email, or date values, retaining the `from` object and its `name` and `email` properties. Do not replace missing values with empty strings, alternative dates, or localized display placeholders. Presentation of missing metadata is the frontend's responsibility.

**Folder listing errors:** Both individual-message and grouped-conversation retrieval use the following error codes without `data`: `folder-not-found` when the requested folder does not exist; `folder-not-selectable` when the folder does not permit selecting messages; and `folder-list-failed` when the listing cannot be retrieved. Use the standard request-bound error response for explicit requests and the same codes in standalone error notifications for automatic refresh under RTSN008–RTSN009. Unavailable sorting or conversation-grouping capabilities are not errors; apply the established fallback rules. Partial counter failures use the warning result for explicit requests and an independent warning for automatic refresh under RTRM007.

**Metadata retrieval and response identity:**

Use `date_sent` for the date declared in the message's `Date` header and `date_received` for the IMAP `INTERNALDATE` value in individual-message listings and grouped-conversation representative metadata. Reuse these names in advanced-search results. `date_received` describes the server's internal message date, which need not equal actual SMTP delivery time for copied or imported messages.

1. Once the page's UIDs are known, retrieve their listing metadata using **one `UID FETCH` for that page**, requesting `UID`, `FLAGS`, `ENVELOPE`, `INTERNALDATE`, `RFC822.SIZE`, and `BODYSTRUCTURE`, as applicable.
2. Use the MIME structure to identify downloadable attachments without downloading attachment contents or message bodies. This listing operation must not itself mark messages as read.
3. Preserve the effective page order when assembling the response; do not assume that the order of individual `FETCH` responses necessarily matches the sorted UID sequence.
4. Include the full folder name and its **current `UIDVALIDITY` once at response level**, plus the message UID in each entry, rather than duplicating the folder identity in every entry. Provide the information needed to navigate pages and distinguish effective sorting/filtering from requested preferences.
5. If `UIDVALIDITY` changes while resolving a page, do not present cached results from the previous UID generation as valid. Follow the existing safe-identity and failure/recovery rules.

The grouped-conversation listing (`thread_view = true`) has separate threading, grouping, representative-message, aggregate-counter, sorting, and pagination requirements. It must not be implemented by simply relabeling this individual-message list.

**Related requirements:** RFRM012–RFRM016, RFRM053–RFRM060, RFRM062, RFRM064; RTGS003–RTGS007; RTCA session/capability-cache rules; RTSN003–RTSN006.

### Grouped conversation listings

#### RTRM007 — Grouped conversation structure and folder-local quick filters

**Grouped-conversation list delivery:** Reuse `get_folder_messages` under RTRM006. Explicit grouped retrieval returns the common response with `result.type: "success"` (or warning for incomplete counters) and `result.data.mode: "thread_list"` plus the established representative metadata, counters and effective view context. Automatic grouped refresh retains `type: "thread_list"` with its existing `data` schema. When grouping is unavailable, use the individual-message mode. Explicit failures use `result.type: "error"`.

When the effective account preference is `thread_view = true`, Postela must use **`UID THREAD REFS`** on the selected IMAP mailbox to obtain the server-provided conversation structure.

- Retrieve the **complete conversation structure of the selected folder**, including messages that do not match the currently active quick filters. Quick-filter application must not determine the initial membership of a conversation.
- Return at most one grouped entry for each conversation represented in that folder. A conversation may also be represented independently in the listing of another folder in which it has physical messages.
- If the IMAP server does **not** advertise `THREAD=REFS`, use the individual-message listing described in `RTRM006`. Preserve the saved `thread_view` preference and inform the client of the unavailable grouped-list capability.
- The conversation structure **may be cached temporarily per authenticated session** within the separate limits already defined in `RTGS025`, without persisting a message/conversation index. The conversation-structure cache lifecycle and invalidation rules are defined below.

**Folder-local quick filtering:**

1. Apply quick filters **only to messages physically present in the currently selected IMAP mailbox**, excluding its subfolders and all other mailboxes, regardless of `thread_multifolder`.
2. Use IMAP `UID SEARCH UNSEEN` for unread messages, `UID SEARCH FLAGGED` for flagged messages, and `UID SEARCH UNSEEN FLAGGED` when both filters are active (**AND** semantics). When no quick filter is active, every conversation in the selected folder is eligible.
3. Intersect the returned matching UIDs with the members of each conversation in the complete `UID THREAD REFS` structure for that folder, reusing the cached structure if available. **Do not rebuild the thread structure by running `THREAD REFS` only on filtered messages.**
4. Include a conversation in the filtered listing if **at least one of its messages belonging to the currently selected folder** matches every active filter. Do not search other folders to determine whether a conversation qualifies.
5. Filtering must not split a conversation, change its complete membership, or reduce its reported conversation counters to the subset of matching messages. Technical rules for counter calculation and representative selection are specified separately.

**Representative message when the IMAP server supports `SORT`:**

1. Determine each conversation's representative **only from its messages in the currently selected folder**. With no quick filters, select its most recent message; with `UNSEEN`, `FLAGGED`, or both, select its most recent message that satisfies all active filters.
2. Obtain the server's message-date ordering through `UID SORT` and cross-reference the resulting ordered UIDs with the complete folder-local `UID THREAD REFS` conversation structure. Where quick filters are active, use the folder-local matching UID set already obtained via `UID SEARCH` when selecting a representative.
3. Select the first eligible UID in the resulting most-recent-first order for each conversation. **Do not infer message recency from the numerically largest UID** and do not fetch metadata for the entire folder solely to choose representatives.
4. This representative-selection ordering is **independent of the user's requested sorting criterion for the conversation listing**. Grouped-list sorting and pagination are separate decisions.

**Representative message when the IMAP server lacks `SORT`:**

1. Obtain the full folder-local conversation structure through `UID THREAD REFS` and apply the approved folder-local quick filters.
2. **Do not sort the complete folder locally** or retrieve metadata for every message to emulate missing IMAP sorting. For the unsorted fallback, retain the conversation order provided by IMAP and determine the requested page of conversation entries first.
3. Only for conversations on that page, use `UID FETCH` to obtain the necessary message dates of their eligible member UIDs. When quick filters are active, restrict candidates for representative selection to members matching every active filter.
4. Choose the most recent eligible message in the selected folder as the representative of each listed conversation. This fallback must not query messages in other folders merely to choose representatives.
5. Keep this date retrieval limited to the page's conversations; do not download full message bodies or attachments. The backend must not claim that the **conversation listing itself** is sorted when the server supplies no usable sorting capability.

**Grouped-conversation sorting and pagination when `SORT` is available:**

1. Obtain or reuse the complete folder-local `UID THREAD REFS` conversation structure, apply approved folder-local quick filters, and determine one eligible representative UID for each matching conversation using the representative-selection rules above.
2. Use IMAP **`UID SORT`** to request message UIDs in the effective sorting criterion and direction chosen by the client, applying the previously agreed available-criterion fallbacks. The IMAP server performs the ordering; Postela must not retrieve every message's metadata to sort locally.
3. Cross-reference the server-ordered UIDs with the **representative UID of each eligible conversation**, retaining each representative only once to form an ordered list of **conversations**, not individual messages.
4. Apply `page_size` and the requested page to that ordered list of conversations **after** folder-local filtering and conversation ordering. `page_size` therefore counts conversations when `thread_view = true`. Apply the shared page-count limit, actual-count reporting, and page-bound handling from `RTGS004` and `RTRM006` to grouped lists.
5. Fetch only the listing metadata needed for the representative messages of the requested conversation page, without fetching full bodies or attachments. Preserve the computed conversation order in the response.
6. **Do not use `CONTEXT=SORT` `PARTIAL` directly to page conversations:** its range refers to message positions, which do not correspond to conversation positions. Even when partial results are supported, the grouping and deduplication of representative UIDs must precede pagination.

**Grouped-conversation entry structure:** Reuse the complete individual-message entry structure defined in RTRM006 for each conversation's representative, adding only the `thread` object containing `count`, `unread`, and `flagged`. Both `thread_list` and `message_list` carry their entries in `data.messages`; do not introduce a separate `data.threads` property. For explicit retrieval, `result.data.mode` distinguishes the listing modes; for automatic state updates, the outer message `type` distinguishes them. All other metadata and `flags` describe the representative message only, whereas `thread` contains aggregate conversation counters according to the effective `thread_multifolder` preference. Do not introduce an additional conversation identifier or a nested duplicate of the representative message. The representative's identity is established by its `uid` and the listing-level `path` and `uidvalidity`.

```json
{
  "uid": 12583,
  "subject": "Reunión de proyecto",
  "from": {
    "name": "Pedro García",
    "email": "pedro@example.com"
  },
  "date_sent": "2026-12-12T10:30:00+01:00",
  "date_received": "2026-12-12T10:30:05+01:00",
  "size": 24580,
  "flags": {
    "read": true,
    "answered": false,
    "flagged": true,
    "draft": false
  },
  "has_attachments": true,
  "thread": {
    "count": 8,
    "unread": 3,
    "flagged": 2
  }
}
```

**Folder-local conversation counters (`thread_multifolder = false`):**

1. Use the complete conversation membership returned by `UID THREAD REFS` for the selected mailbox (or the valid cached structure) to determine the physical UID members of each conversation.
2. For read and flagged state, request `UID SEARCH UNSEEN` and `UID SEARCH FLAGGED` in **that same mailbox**. Reuse compatible search results already retrieved for folder-local quick filters, rather than repeating queries unnecessarily.
3. Compute `thread.count` as the number of member UIDs in the conversation's folder-local structure; compute `thread.unread` and `thread.flagged` by intersecting those member UIDs with the respective `UNSEEN` and `FLAGGED` search results.
4. Calculate and include these counters **only for conversations on the requested conversation page**, even when an IMAP search returns matching UIDs from the whole selected mailbox.
5. These counters cover **all member messages physically in the selected folder**, regardless of which messages matched the active quick filters. Do not include related messages from other folders when `thread_multifolder = false`.
6. Do not use per-message `FETCH` solely to count unread or flagged messages; rely on the IMAP search results and the conversation structure.

**Cross-folder conversation counters (`thread_multifolder = true`):**

1. Determine the conversations included in the requested page using the **selected folder's** complete `UID THREAD REFS` structure, quick filters, representative selection, sorting, and pagination as agreed above. Do not expand the folder-local quick-filter scope or change which conversations appear on that page.
2. **Only for conversations on that page**, discover their related physical messages in other available account folders on demand, using explicit `Message-ID`, `In-Reply-To`, and `References` relationships. Do not treat a matching subject or sender alone as proof of conversation membership.
3. Track each discovered physical message with its source folder, `UIDVALIDITY`, and UID. Distinct physical copies sharing a `Message-ID` must still be counted separately.
4. Obtain the necessary read and flagged state from IMAP without downloading message bodies or attachments. Derive `thread.count` from the number of discovered physical messages, `thread.unread` from messages without `\\Seen`, and `thread.flagged` from those with `\\Flagged`.
5. If querying another folder fails, **preserve the folder-local listing and quick filters**. Apply the existing transient-connection retry policy. Return `null` for any affected aggregate counter that cannot be established reliably, together with identifiable error information; never present a partial value as an exact count. Counters that remain reliable may still be returned.
6. Do not persist a local message or conversation index. Cross-folder discovery is performed only for the page's conversations, not for conversations on other pages.

**Incomplete conversation counters warning:** When cross-folder counter retrieval under `thread_multifolder = true` encounters failures, preserve the available listing with affected unreliable counters set to `null`. For explicit `get_folder_messages`, return `result.type: "warning"`, `result.code: "thread-counters-incomplete"`, and `result.data` containing the listing, `mode: "thread_list"`, and `failed_folders` (full IMAP paths of failed folder queries). For automatic refresh, retain the available `thread_list` state update and its independent warning shown below, once per newly detected failure. Do not duplicate affected conversation identities or counter names; the null counters identify them.

```json
{
  "type": "warning",
  "code": "thread-counters-incomplete",
  "data": {
    "failed_folders": ["INBOX/Archivo", "Sent"]
  }
}
```

**Conversation-structure cache lifecycle:**

1. **Create on demand:** when a session first requests a grouped listing for a folder, obtain its complete `UID THREAD REFS` structure and retain it for potential reuse, subject to the cache capacity defined in `RTGS025` (automatic sizing by default, with an explicit positive integer override through TOML).
2. **Reuse:** preserve the same folder's structure when requesting other pages, applying different folder-local quick filters, or changing the conversation-list sort order. These changes do not, by themselves, modify the underlying conversation membership.
3. **Switch folders:** hold the structure for **at most one selected folder per session**. Discard the previous folder's cached structure when another folder's structure is needed. Keep caches separate for different authenticated sessions.
4. **Invalidate on membership changes:** invalidate the affected folder's cached structure after message arrival, expunge/deletion, or movement that changes its membership, or when `UIDVALIDITY` changes. Flag-only changes (`\\Seen`, `\\Flagged`) do not invalidate conversation relationships; refresh or invalidate the affected unread/flagged counters separately.
5. **Regenerate only on demand:** an invalidation must not immediately execute another `UID THREAD REFS`. Rebuild when the session next requests a grouped listing that needs the structure. Avoid duplicate concurrent reconstructions for the same session and folder.
6. **Handle disconnections:** retain a valid structure across transient client WebSocket disconnections while the backend session remains valid. Invalidate it if IMAP monitoring is interrupted and changes could have been missed.
7. **Release:** discard the cache on explicit logout, session expiration or invalidation, and backend restart, following the established session lifecycle.
8. **Exceeding capacity:** if a folder's complete thread structure exceeds the configured UID limit, process the requested page using that result, then discard the structure without retaining a truncated cache. Exceeding cache capacity must never prevent accessing a large folder or artificially reduce `page_size`.

This cache is temporary and session-scoped: it does not persist a message or conversation index and does not create a per-client persistent IMAP connection.



**Related requirements:** RFRM012, RFRM014–RFRM015, RFRM053–RFRM054, RFRM057; RTGS025; RTRM006.

