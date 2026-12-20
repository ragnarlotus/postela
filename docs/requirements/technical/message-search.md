# Message search

**Group:** `RTRM`

Part of [Reading and management](./reading-and-management.md). Requirement identifiers and contracts remain part of the same approved group.

## Contents

- [RTRM014 — On-demand IMAP message search](#rtrm014--on-demand-imap-message-search)

## Technical requirements

### Message search

#### RTRM014 — On-demand IMAP message search

**Mailbox scope supplied as an explicit array of IMAP folders:**

1. Reuse the server-derived IMAP mailbox inventory from `RTRM001` to validate the names and selectable status of folders specified by the client, including unsubscribed and non-selectable folders.
2. **Single required scope representation:** every new advanced search must include a **nonempty array of concrete IMAP mailbox names**. The client produces this array for **one folder, multiple folders, or all folders**; the backend must not support a separate entire-account scope flag, a default scope, or an implicit fallback. If the array is absent or empty, return an identifiable **search-scope-required** error **before executing IMAP searches**, without caching a result.
3. **Exact target folders:** validate **every supplied mailbox name** against the current server-derived IMAP inventory before executing the search. If any requested mailbox is absent, return the approved **folder-not-found** error, without executing or caching the search. **Deduplicate repeated mailbox names**, and search only the resulting set of explicitly provided physical folders. Do **not** implicitly expand descendants or discover additional search targets. When a frontend selection includes descendants, the frontend must enumerate their mailbox names in this array.
4. **All-folder selection is client-side:** when the user selects all folders, the client sends the same mailbox-name array containing all relevant available folders, including `Trash`, `Junk`, and unsubscribed folders. The backend treats this identically to any other multi-folder array, without special flags or implicit exclusions.
   **Fixed scope for the active search:** retain this explicit, deduplicated mailbox-name array as part of the session's active search definition. **Never recalculate it from the current mailbox inventory** during cache reuse or regeneration. Newly created mailboxes outside the original array are not searched or added automatically, even if the frontend originally selected all folders. Including them requires a new explicit search request with the updated array.
5. For every **selectable mailbox** in the supplied array, perform a server-side **`UID SEARCH`** using an on-demand IMAP connection. Do not download message bodies or attachments merely to evaluate the search. Do not attempt `UID SEARCH` on non-selectable (`\Noselect`) folders; they do not cause their descendants to be searched unless those descendants are separately listed in the array.
6. Preserve the containing **mailbox, its current `UIDVALIDITY`, and each matching UID** as the identity of every result, including results spanning several mailboxes.
7. Distinguish successful searches with no matches from failed mailbox queries. Report which mailboxes failed and do not present partial multi-mailbox results as exhaustive; retain valid results from successfully queried mailboxes when possible.

**Text and message-flag search criteria:**

1. Support sender searches with IMAP `FROM`; recipient searches with `TO`, `CC`, and `BCC`. An all-recipients criterion matches any of these recipient fields.
2. Support subject searches with `SUBJECT`, message-body searches with `BODY`, and searches across message headers and body with `TEXT`. Keep body-only and headers-plus-body searches distinct.
3. Support message-state searches using IMAP `SEEN`/`UNSEEN` (read/unread), `FLAGGED`/`UNFLAGGED` (flagged/unflagged), and `ANSWERED`/`UNANSWERED` (answered/unanswered). Do **not** introduce standalone `DRAFT`/`UNDRAFT` search filters; drafts can be accessed through their mailbox.
4. Evaluate these criteria on the IMAP server through `UID SEARCH`, without downloading messages to examine their content, persisting a local message index, or duplicating IMAP flag state.
5. Preserve the containing mailbox, `UIDVALIDITY`, and matching UID for each result, as already required by the approved search-scope behavior.

**JSON representation of text search criteria:**

1. Represent text predicates as `{ "field": "<name>", "value": "<nonempty string>" }`, where `<name>` is `from`, `to`, `cc`, `bcc`, `recipients`, `subject`, `body`, or `text`. Do not require a separate comparison operator.
2. Map `from` to IMAP `FROM`, `to` to `TO`, `cc` to `CC`, `bcc` to `BCC`, `subject` to `SUBJECT`, `body` to `BODY`, and `text` to `TEXT`. Translate `recipients` to a grouped logical OR across `TO`, `CC`, and `BCC` so its internal grouping remains intact when nested under other operators.
3. Reject empty or non-string values and unsupported fields. Use the IMAP server's standard substring-matching semantics; do not claim to support SQL `LIKE` wildcards or regular expressions.
4. Encode and quote input safely as data in IMAP queries, including the appropriate character-set handling, and never splice client values as raw IMAP syntax. Allow these conditions within the approved `AND`/`OR`/`NOT` criteria tree.

**Received-date search criteria:**

1. Date filtering uses **only `date_received`** (the IMAP message `INTERNALDATE`), with optional calendar-date **start** and **end** fields. Do not expose a `date_sent` date filter or a date-type selector.
2. Translate an inclusive start date to IMAP `SINCE <date>`; translate an inclusive end date to `BEFORE <next-calendar-date>` because `BEFORE` is exclusive. Calculate the following **calendar day**, rather than adding a fixed duration in hours.
3. When start and end are the **same calendar date**, apply both `SINCE` for that date and `BEFORE` for the following date. Do not use `ON` or introduce a separate exact-date parameter.
4. Encode a date condition in the JSON criteria tree as `{ "field": "date_received", "start": "YYYY-MM-DD", "end": "YYYY-MM-DD" }`, with `start` or `end` individually optional but at least one required. Validate strict calendar dates without time or timezone, and reject absent/empty bounds, invalid dates, and intervals where `start` is later than `end`. An omitted date filter contributes no date search key; an explicit date-condition object with neither bound is invalid.
5. Run the date criteria server-side via `UID SEARCH` for each in-scope mailbox, according to IMAP's internal-date calendar-day comparison, without downloading messages to inspect timestamps.

**Nested boolean composition of search criteria:**

1. Accept search criteria and their **logical grouping** from the client application, supporting nested combinations of **AND**, **OR**, and **NOT**. Do not restrict searches to a single global AND/OR operator.
2. Translate each requested condition and group into the equivalent server-side IMAP `UID SEARCH` search-key expression: juxtaposed keys for AND, IMAP's binary `OR` for alternatives (nested where necessary), and `NOT` for negation, preserving group precedence.
3. Preserve grouped semantics when a condition is itself composite, such as an all-recipients match over `TO`, `CC`, and `BCC`. Validate the requested criteria and structure and construct IMAP commands safely rather than passing arbitrary client-provided IMAP syntax through to the server.
4. Use the approved **JSON search request format** specified below; the frontend search interface is independently designed by each client.

**JSON logical-group structure and validation:**

1. Encode every logical group as `{ "operator": "AND" | "OR" | "NOT", "conditions": [...] }`, allowing individual condition objects or other nested logical groups as children.
2. Require **one or more** children for `AND` and `OR`; a single child is permitted. Require **exactly one** child for `NOT`, which may itself be a nested group. Reject empty groups, unknown operators, malformed `conditions`, and incompatible structures before querying IMAP.
3. Support nested groups, including a `NOT` around a nested group; preserve the exact logical precedence when building safe IMAP search-key expressions.
4. Do not impose an arbitrary nesting-depth limit as a functional restriction; apply reasonable technical safety limits to prevent excessive resource usage.
5. Example: `{ "operator": "AND", "conditions": [{ "operator": "OR", "conditions": [{ "field": "from", "value": "pepe" }, { "field": "from", "value": "juan" }] }, { "operator": "NOT", "conditions": [{ "field": "flagged", "value": true }] }] }`.

**Initial advanced-search request envelope:** Use `operation: "search"` in the standard WebSocket request envelope under RTCA027. Supply required `params.folders` and `params.criteria`, and optional `params.sort` (`by`, `direction`), as defined below. Do not include `page`, `page_size`, or `search_id`. The request replaces the session's active search and returns its first results page under the established search lifecycle and pagination rules.

```json
{
  "type": "request",
  "operation": "search",
  "params": {
    "folders": ["INBOX", "Archive"],
    "criteria": {
      "operator": "AND",
      "conditions": [
        {
          "field": "subject",
          "value": "factura"
        },
        {
          "field": "read",
          "value": false
        }
      ]
    },
    "sort": {
      "by": "date",
      "direction": "desc"
    }
  }
}
```

**Client-to-backend JSON request for an advanced search:**

1. Accept a JSON object with `folders` (required array of concrete IMAP mailbox names), `criteria` (required tree of supported simple conditions and nested logical groups), and optional `sort` (`by` criterion and `direction`). No separate all-folders flag or implicit mailbox scope is permitted.
2. Represent a logical group by an `operator` (`AND`, `OR`, or `NOT`) and nested `conditions` where appropriate, and a simple text condition by its supported `field` and `value`. Groups can be nested. Do not impose an arbitrary depth limit; enforce reasonable technical safety limits.
3. For example, an expression matching messages with subject containing either "almuerzo" or "comida" and sender containing "pepe" can be represented as:

   ```json
   {
     "folders": ["INBOX", "INBOX.Personal"],
     "criteria": {
       "operator": "AND",
       "conditions": [
         {
           "operator": "OR",
           "conditions": [
             {"field": "subject", "value": "almuerzo"},
             {"field": "subject", "value": "comida"}
           ]
         },
         {"field": "from", "value": "pepe"}
       ]
     },
     "sort": {"by": "date", "direction": "desc"}
   }
   ```

4. Validate folder names, supported criteria, fields, operators, values, and tree structure before generating safe backend-controlled IMAP search commands. Reject arbitrary IMAP syntax supplied by the client. Preserve the previously agreed `invalid-search-criteria` and `search-scope-required` handling.
5. Continue applying established search defaults when `sort` is omitted. A search-specific sort override does not modify saved account preferences. Later pagination requests reuse the active session search definition and cached ordered identities rather than resubmitting the full JSON criteria.
6. The approved three-part request structure is complemented by the criterion-specific encodings and page and error response contracts defined in this requirement.

**Boolean field encoding in JSON search criteria:**

1. Represent each boolean condition as `{ "field": "<name>", "value": true|false }`, where `<name>` is one of `read`, `flagged`, `answered`, or `has_attachments`. Require actual JSON booleans; do not interpret strings or numbers as boolean flags.
2. Translate `read: true/false` to IMAP `SEEN`/`UNSEEN`, `flagged: true/false` to `FLAGGED`/`UNFLAGGED`, and `answered: true/false` to `ANSWERED`/`UNANSWERED`. Evaluate `has_attachments: true/false` using the already approved MIME `BODYSTRUCTURE` inspection, not an unsupported IMAP flag.
3. Allow all these simple conditions anywhere in the approved nested `AND`/`OR`/`NOT` criteria tree. A separate comparison operator is unnecessary for boolean conditions; retain the previously approved search validation, resource limits, and safe IMAP-expression construction.

**JSON representation of size criteria:**

1. Use simple condition objects with `field = "size"`, `operator = "gt"` or `"lt"`, and an integer `value` measured in bytes. These comparisons are strict: `gt` maps to IMAP `LARGER` and `lt` maps to IMAP `SMALLER`.
2. Require non-negative integer values; reject incompatible JSON types, unsupported operators, and invalid thresholds before querying IMAP. Unit display and conversion remain client responsibilities.
3. To express an interval, combine two size conditions in an `AND` group; for example `{ "operator": "AND", "conditions": [{ "field": "size", "operator": "gt", "value": 1048576 }, { "field": "size", "operator": "lt", "value": 10485760 }] }` matches messages strictly between 1 MiB and 10 MiB. Reuse the existing general nested logical-group structure; do not add a separate size-range operator.

**Message-size search criteria:**

1. Support strictly **larger than** and strictly **smaller than** byte thresholds using the standard IMAP `LARGER <n>` and `SMALLER <n>` search keys, respectively.
2. Interpret `<n>` as the **entire message size in bytes** (`RFC822.SIZE`), not the size of its attachments or rendered body.
3. Accept only non-negative integer byte values, validating input before generating IMAP commands. The client is responsible for any user-friendly display or unit conversion.
4. Allow size conditions to participate in the already approved nested `AND`/`OR`/`NOT` search expressions, and evaluate them server-side via `UID SEARCH` without downloading messages to calculate size.

**Attachment-presence search criterion:**

1. Support a **boolean attachment-presence condition** (`true` for messages containing downloadable attachments, `false` for messages without them) according to `RFRM048`. Reuse the MIME-part metadata interpretation and attachment-identification rules from `RTRM008`, rather than using an unrelated definition for searches.
2. Because standard IMAP `SEARCH` has no portable predicate with this attachment definition, evaluate this criterion in Postela using **`UID FETCH BODYSTRUCTURE`** for the messages requiring examination. Group requests by mailbox and UID sets and batch them when appropriate. **Do not download message bodies or attachment content** for this search.
3. Run all other server-supported predicates through `UID SEARCH` as already approved. Compose their results with attachment-presence checks according to the **full nested AND/OR/NOT expression**; never prefilter on one OR branch in a way that excludes messages which could match the attachment branch. This can require inspecting the MIME structure of many messages, including messages without matches on other branches.
4. Respect the `RFRM048` distinction between **downloadable files** (including previewable files) and **inline CID images used only to render message content**; the presence of an additional MIME part by itself does not establish an attachment.
5. Preserve each matching message's folder, `UIDVALIDITY`, and UID, and retain the existing per-mailbox failure/partial-result reporting. Do not introduce persistent message indexes.

**Attachment classification from MIME metadata (without retrieving HTML):**

1. Treat MIME parts explicitly declaring `Content-Disposition: attachment` as **downloadable attachments**, including files whose type would also allow a preview.
2. **Exclude images with a `Content-ID` that are declared `inline` within `multipart/related`**, treating them as content-rendering resources for the purposes of attachment-presence search. Do not require inspecting the message HTML to confirm a `cid:` reference.
3. Classify all other potentially downloadable parts using the existing `RTRM008` MIME metadata and attachment-identification rules; neither the mere presence of a separate MIME part nor an arbitrary `Content-ID` alone establishes a downloadable attachment.
4. Use this **metadata-based approximation consistently for search results**. `BODYSTRUCTURE` does not prove whether an inline CID image is actually referenced in HTML; do not claim to have verified that fact or download HTML to check it.

**Global ordering rules for search results:**

1. Support temporary **ascending and descending** sorting of advanced-search matches by `date` (message date), `folder`, `sender_name` (sender display name), `sender_email` (sender email address), or `subject`, as required by `RFRM061`.
2. If a request does not override sorting, use administrator-overridable Postela TOML defaults, initially `[search].sort_by = "date"` and `[search].sort_direction = "desc"`. Keep these defaults separate from the account's ordinary folder-listing sort preference. A search-specific override must **not persist** changes to account preferences.
3. Sort the **single combined result set across all searched mailboxes**, then apply **global pagination**. Never sort and paginate each mailbox independently before combining the results.
4. Report the effective sorting criterion and direction to the client only when the applied ordering differs from the requested ordering or, when omitted, the configured default ordering, using the conditional `result.data.sort` field defined below. If `sender_name` metadata is unavailable, prefer `sender_email` with the requested direction; otherwise follow the metadata-availability fallbacks of `RFRM061` (available descending date, then another available criterion). The absence of an IMAP server-side sorting extension does **not** prevent sorting search results.
5. Execute the search via IMAP in every in-scope mailbox, then **fetch in batches only the metadata required to sort the complete matching result set** (`ENVELOPE`, `INTERNALDATE`, or other required header metadata according to the sort field). Do not download message bodies or attachments, and do not introduce a persistent search index.
6. Combine all matches across mailboxes, **sort them in Postela memory**, and use a stable, deterministic tie-break based on physical message identity (mailbox, `UIDVALIDITY`, UID). Apply **global pagination only after ordering** the combined matches; never paginate per mailbox before merging or sort only the requested page.
7. Fetch any additional listing metadata **only for the resulting page**; reuse sorting metadata already available rather than repeating the same fetch unnecessarily. This strategy can require retrieving metadata for many matching messages before the first page is returned.
8. Continue to report per-mailbox failures and partial results accurately. Maintain the already approved global sort defaults and temporary request overrides.

**Administrator-controlled limit on search matches and MIME-inspection candidates:**

1. Enforce the single positive-integer administrator TOML setting `[search].max_results` defined in `RTGS028`, initially **500**. Users and clients cannot override it; it is independent of folder-list `page_size` and search pagination.
2. Apply this **same limit** to **both** the final number of matching physical messages across all in-scope folders and the number of candidates requiring `UID FETCH BODYSTRUCTURE` inspection for attachment-presence conditions. Do not introduce separate or independently configurable limits.
3. Perform server-side `UID SEARCH` and collect the required UID candidates and counts before mass-fetching sort metadata. When attachment-presence conditions are involved, use only logically safe server-side prefilters that do not exclude possible matches to other branches of the nested Boolean expression; count all candidates that require MIME inspection.
4. If **either** the final match count or the number of messages requiring MIME inspection **would exceed** `max_results`, reject the search with a distinct `search-limit-exceeded` response instructing the client to request narrower criteria. It is acceptable to stop processing once an over-limit count has been established; do not claim to know a complete match count if the search was terminated early.
5. **Never** silently truncate or paginate a subset as if it were the complete matching result. Only after both applicable limits are satisfied may Postela sort all definitive matches in memory and apply global pagination, as approved above.

**Session-scoped ordered search-result cache for pagination:**

1. After an initial search satisfying the shared `search.max_results` limit, even when **some mailbox searches have failed**, order the available matches and retain the **ordered list of physical message identities** (mailbox, `UIDVALIDITY`, UID) in memory for subsequent pages. Preserve whether the result is complete or partial.
2. Maintain **at most one advanced-search result cache per authenticated session**, independent of other sessions and the existing folder-list and conversation caches. The cached identities must represent the same search scope, criteria (including nested boolean groups), effective sorting and direction, and underlying mailbox UID generations; do not reuse them for a different search.
3. **Subsequent page requests** reuse this ordered identity list, applying pagination globally to that list and fetching only the additional metadata required for the requested page. They must not rerun the full IMAP search or global ordering while the cached result remains valid.
4. **A new advanced search replaces** the existing search-result cache for that session. The cache may contain **at most `search.max_results` message identities**; never persist message bodies, attachments, a local search index, or a separate searchable message-metadata collection.
5. Invalidate the affected session search caches when IMAP notifications or confirmed operations change membership, match criteria, sorting values, mailbox availability, or `UIDVALIDITY` for any participating mailbox. Invalidation triggers **no immediate re-query**; rebuild only when that session next requests the affected search or page, and do not serve stale identities as current results.
6. Keep the cache across transient WebSocket reconnections only while its authenticated backend session remains valid. Release it on logout, session invalidation or expiry, and backend restart, using the established session lifecycle and without maintaining a persistent IMAP connection.
7. Preserve per-mailbox failure details and an explicit **complete/incomplete status** alongside the cached identities throughout pagination. Use that information for the request-bound warning result under RTCA029; do not include `incomplete` or `failed_folders` in successful cached-page results. Never claim the result is exhaustive after a partial failure, or that cached identities remain valid after relevant mailbox state changes.

**Automatically rebuild an invalidated search when a page is requested:**

1. Retain the **active search's scope, criteria (including nested boolean groups), and effective sorting options** in its authenticated-session cache alongside the ordered physical message identities, so the backend can rerun the same search without requiring the client to reconstruct it for a subsequent page request.
2. When a relevant mailbox change invalidates the ordered results, **do not rerun the search immediately**. On the **next page request for that same active search**, automatically rerun the original search across its scope, recompute the full combined result and global ordering, and replace the invalidated identities before selecting the requested page.
   **Before regenerating**, validate that **every mailbox in the original, unchanged search array still exists** in the current IMAP inventory. If **any** has been deleted or renamed, return **`folder-not-found`** without executing a partial search, without serving the invalidated cached results, and without creating a replacement result cache. Do not silently drop the missing folder, expand the scope, or treat it as an ordinary per-mailbox search failure; the client must explicitly start a new search with an updated folder array.
3. Reapply the current administrator-controlled **`search.max_results` limit** to both final matches and any `BODYSTRUCTURE` inspection candidates during regeneration. If it is exceeded, return the previously defined `search-limit-exceeded` error rather than a truncated page.
4. After regenerating the search, recalculate its available pages using the updated `total_results` and effective `page_size`, and apply the **same bidirectional page-bound clamping** used when the cache is already valid: below page 1 goes to page 1, above the last available page goes to that last page, and an in-range request stays unchanged. Message additions, removals, moves, or metadata changes may shift entries between pages; never return stale cached positions.
5. Preserve existing partial-failure and uncertain-result reporting if the regenerated search cannot cover every mailbox; **cache and paginate the available partial results** with their incomplete status. A new explicitly requested search still replaces the session's active search and cache.

**Partial search failures and pagination of incomplete results:**

1. If **at least one in-scope selectable mailbox is searched successfully** while one or more others fail, **keep the successfully retrieved matches**, order them globally among the available results, and **cache this partial ordered list** for the active authenticated session, subject to `search.max_results`. This also applies when the successful mailbox searches return no matches.
2. Preserve an explicit **incomplete-results indicator** and details of the failed mailboxes in the session search state for the initial search and all subsequent pages from that cache. Report these details in the warning result of the execution that detects the failures under RTCA029, without repeating them on successful cached-page retrieval.
3. **Do not treat the partial failure itself as cache invalidation.** Following page requests must reuse the same incomplete cached result without automatically retrying failed mailbox searches. To retry those mailboxes the client must initiate a **new explicit search** at the user's request, replacing the prior cache.
4. Continue to invalidate the cache for **actual relevant mailbox changes** as previously approved; only that independent invalidation causes an automatic regeneration on a later page request. If regeneration fails partially, its new partial result is likewise cached and marked incomplete.
5. Return **one `total_results` count** equal to the number of message identities actually obtained in the current ordered result cache, even when the search is incomplete. Use that same count for pagination across the available results. Report the incomplete-results condition through the request-bound warning code and failed mailboxes in its data; do not set `total_results` to `null` or introduce a separate hypothetical account-wide count. The incomplete status tells the client that additional matches may exist outside the successfully searched mailboxes.

**All searched mailboxes fail:**

1. If **every attempted selectable mailbox search fails** and none succeeds, return an identifiable **search-failed** error with the available per-mailbox failure details. **Do not return `total_results = 0` as though the search had succeeded**, and do not save an empty or partial ordered-result cache for that failed execution.
2. Apply the same rule when regenerating an invalidated search. Do not serve its previously invalidated cached identities as current results or retain a failed regeneration as a usable cache.
3. A search that **successfully checks all applicable mailboxes and finds no messages** is instead a completed search with `total_results = 0` and page 1 empty. If some mailboxes succeed with zero matches and others fail, use the approved **partial-result cache** and incomplete-results indication, with `total_results = 0`.
4. If the resolved search scope contains **zero selectable IMAP mailboxes**, including a non-selectable (`\Noselect`) folder without selectable descendants, **do not issue `UID SEARCH`**. Return a **successful, complete** search response with `total_results = 0`, an empty page 1, and no mailbox failures or incomplete-results status. **Cache the empty ordered result** for this active search under the same session rules as a successful zero-match search. Do not classify the absence of attempted mailbox searches as an all-mailbox failure.

**Successful JSON search-result response and listing metadata:**

1. Return a single result structure for one-folder and multi-folder searches: `messages` (ordered page entries), `total_results` (actual number of obtained matching messages), `page` (effective page), and `total_pages` (number of accessible pages at the account's effective page size, capped by `[pagination].max_number_pages` under `RTGS004`). Do not include redundant `page_size`. Include `result.data.sort` with `by` and `direction` only when the actual ordering differs from the requested ordering or, when no override was supplied, the configured default ordering. A sorting fallback alone is not a warning.
2. For **every** entry in `messages`, return its `folder`, `uidvalidity`, and `uid`, even when searching only one mailbox. Unlike `RTRM006` single-folder listing responses, search results do not lift the mailbox identity to the response level.
3. Reuse `RFRM013` and the individual listing metadata retrieval of `RTRM006`: provide `subject`, sender (`from` display name and email when present), message `date_sent` (message Date header), `date_received` (IMAP INTERNALDATE), `size`, `flags`, and `has_attachments`. Request the necessary `ENVELOPE`, `INTERNALDATE`, `RFC822.SIZE`, `FLAGS`, and `BODYSTRUCTURE` metadata only for the resulting page, **reusing any data already retrieved for global sorting** rather than fetching it twice. Do not download bodies or attachment contents. Do not require recipients, body previews, or conversation counters.
4. Preserve the previously approved global result order, page clamping, and available-result `total_results`. With no matches, return `messages: []`, `total_results: 0`, and `page: 1` with an empty page count (`total_pages: 0`).
5. Use `result.type: "success"` and `result.data` for the established search page fields. For a newly detected partial search failure, use `result.type: "warning"`, `result.code: "search-incomplete"`, and the same `result.data` fields plus `failed_folders` (per-mailbox failure details under RTCA029). For complete failure use `result.type: "error"` with the applicable code and contextual data. Do not include a redundant `incomplete` boolean. Preserve the cache and warning reuse rules under RTCA029.

**Common successful search response envelope:** Both `search` and `search_page` use the following structure, with the corresponding requested operation name. Each message contains its full physical identity and the approved RTRM006 individual-message metadata. Use `total_results` for the total obtained matching messages across the active ordered result set, not just the current page; this name also applies to partial search responses. Do not return `page_size` or `search_id` in the successful response. Include `sort` only under the effective-ordering rule above, for both `search` and `search_page`, including cached pages and regenerated results. Apply the same conditional field to partial-search warning responses.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "success",
    "data": {
      "messages": [
        {
          "folder": "INBOX",
          "uidvalidity": 1742638800,
          "uid": 12583,
          "subject": "Factura",
          "from": {
            "name": "Administración",
            "email": "admin@example.com"
          },
          "date_sent": "2026-12-12T10:30:00+01:00",
          "date_received": "2026-12-12T10:30:05+01:00",
          "size": 24576,
          "flags": {
            "read": false,
            "answered": false,
            "flagged": false,
            "draft": false
          },
          "has_attachments": true
        }
      ],
      "total_results": 1,
      "page": 1,
      "total_pages": 1
    }
  }
}
```

**Common partial search response envelope:** For both `search` and `search_page`, when an initial search or a regeneration detects a partial mailbox-search failure, return `result.type: "warning"` and `result.code: "search-incomplete"`. Use the same `result.data` fields and message-entry schema as for success, with the additional `failed_folders` array of objects identifying each failed mailbox by `folder`. Use the requested operation name. Count only actually obtained matching identities in `total_results`; preserve the approved global pagination and zero-match rules. Later page requests served successfully from the same cached incomplete result return success without repeating the warning or `failed_folders`; a subsequent regeneration that detects partial failures returns warning again. Preserve the existing RTCA029 warning and cache semantics.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "warning",
    "code": "search-incomplete",
    "data": {
      "messages": [],
      "total_results": 0,
      "page": 1,
      "total_pages": 0,
      "failed_folders": [
        {
          "folder": "Archive"
        }
      ]
    }
  }
}
```

**Search operation errors:** For `search` and `search_page`, return the standard response envelope with the requested operation name, `result.type: "error"`, and the applicable code below. Apply each code in the operation and execution phase where its condition occurs.

| Code | Meaning | `result.data` |
| --- | --- | --- |
| `search-scope-required` | No mailbox scope was supplied or the supplied array is empty. | Omit. |
| `folder-not-found` | One or more requested mailboxes do not exist, including when validating the retained scope before regeneration. | `folders`: array of missing mailbox names. |
| `invalid-search-criteria` | The search criteria are invalid. | Omit. |
| `search-limit-exceeded` | Either count subject to the configured search-processing limit would exceed that limit. | `max_results`: configured limit. |
| `search-failed` | All attempted selectable mailbox searches failed. | `failed_folders`: array of objects containing `folder`, as in the partial search response. |
| `search-not-available` | A pagination request has no active search definition in the session. | Omit. |

Do not report a match count when the processing limit is exceeded: execution may have stopped before determining the full count. Preserve the existing scope validation, cache, regeneration and partial-result rules. Do not return or cache a successful empty result when all attempted mailbox searches fail.

```json
{
  "type": "response",
  "operation": "search",
  "result": {
    "type": "error",
    "code": "search-limit-exceeded",
    "data": {
      "max_results": 500
    }
  }
}
```

**Advanced-search page size:**

1. Reuse the account's effective `page_size` preference as defined in `RFGS002`/`RTGS004`, including the administrator-configured default, minimum, and maximum and the established user-override fallback behavior. Do **not** add a separate search-specific page-size setting.
2. Every advanced-search page contains **individual matching messages**, independently of `thread_view`. Apply this page size only **after global ordering** of the complete matching result set, both on the initial request and when using or regenerating the session cache.
3. Keep `page_size` and the shared `[pagination].max_number_pages` independent of the administrator-only `[search].max_results` processing cap: pagination never permits exceeding the processing limit and the processing limit does not change the effective page size. All search page-count calculations, including after cache regeneration or a page-size change, use the smaller of the actual page count and the configured maximum; preserve the actual matching-message count.
4. For **all page requests, with a valid cache or after regeneration**, clamp integer page numbers to the available range. If the requested page is **less than 1**, return page **1**; if it exceeds the **last available page**, return that last page; otherwise return the requested page. When `total_results = 0`, return **page 1 with an empty result list**. Return the **effective page number** in the response, allowing the frontend to update navigation without an additional request.

**Change of `page_size` during an active advanced search:**

1. When the effective account `page_size` preference changes, **reuse the existing valid ordered search-result cache** for that authenticated session. The change alone must not invalidate cached message identities, rerun `UID SEARCH`, or repeat global sorting.
2. Recalculate page boundaries using the new effective `page_size`, and paginate the same ordered result identities. This does not change search scope, matching criteria, ordering, `total_results`, or the administrator-controlled `[search].max_results` limit.
3. Apply the previously approved bidirectional page-bound clamping: if the requested page now exceeds the last available page, return that last page; if it is below 1, return page 1; if there are no results, return an empty page 1. Include the effective page number in the response so the frontend can update its navigation without an additional request.
4. If the cache was independently invalidated by a relevant mailbox change, follow the already approved on-demand regeneration rules; a `page_size` change by itself does not cause regeneration.

**Reject advanced searches without effective conditions:**

1. Validate the client-provided search expression before querying any IMAP mailbox. Require **at least one effective supported search criterion**; an absent criteria expression or a tree containing only empty logical groups/operators does not qualify.
2. Reject these requests with an identifiable **invalid-search-criteria** error; do not replace them with IMAP `UID SEARCH ALL` or traverse the account merely to return unfiltered results. Existing folder-listing operations provide unfiltered mailbox browsing.
3. Validate the approved client-to-backend JSON criteria tree specified above; an invalid or empty effective expression is rejected before any IMAP query.

**Search request, page request, and lifecycle under frontend/backend communications:**

1. The initial `search` request supplies the previously defined `params.folders`, `params.criteria`, and optional `params.sort` and **returns the first page** after completing the search. It replaces the current session's prior active advanced search and its result cache.
2. For a subsequent search page, use `operation: "search_page"` in the standard WebSocket request envelope with **only** the required integer `params.page`, with no repeated folders, criteria, sorting, or explicit search identifier. Resolve the active search solely from the authenticated session, reuse the ordered cache when valid, and apply the existing on-demand regeneration and page-clamping behavior otherwise. If no active search exists, return `search-not-available`.

   ```json
   {
     "type": "request",
     "operation": "search_page",
     "params": {
       "page": 3
     }
   }
   ```
3. **Any frontend-initiated request to Postela other than an initial advanced search or a search-pagination request terminates that session's active advanced search.** On receipt of such a request, clear both the ordered search-result identity cache and the retained active search definition (scope, criteria, sorting), whether it requests a folder listing, message reading, a preference operation, or another auxiliary frontend operation. This rule does not clear independent folder-listing or conversation caches.
4. **Backend-originated communications, notifications, and other server-initiated activity do not by themselves terminate the active search or clear its definition.** Distinguish this lifecycle rule from relevant IMAP state changes: those may independently **invalidate the cached result identities while retaining the active search definition**, according to the previously approved on-demand regeneration rules; they are not equivalent to a frontend-initiated non-search request.
5. After a frontend non-search request clears the active search, a later search requires the full initial search request. A page-only request instead receives `search-not-available`; do not reconstruct or regenerate the abandoned search.

**Page requests when no active search exists in the authenticated session:**

1. Distinguish an **invalidated search-result cache**, whose active search criteria are still retained and can be regenerated on demand, from an **absent active search**, for which no search criteria remain in the current session.
2. When a pagination request arrives without an active advanced search in its authenticated session, return an identifiable **search-not-available** error. Do not attempt to reconstruct the prior search from incomplete information or silently start a different search.
3. Let the client **explicitly submit a new search** using criteria it still holds in its own interface. Do not persist search expressions in the database solely to recover after logout, session expiry, backend restart, or reauthentication. Existing authentication/session errors remain governed by the established session rules.

**RTRM014 is complete for the approved scope.** The unified result envelope and cached partial-result reporting follow RTCA027–RTCA029.

**Related requirements:** RFRM044–RFRM050, RFRM061–RFRM062; RTRM001, RTRM006–RTRM007; RTSN.

