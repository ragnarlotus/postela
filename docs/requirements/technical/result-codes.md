# Result and notification code catalog

This catalog indexes stable codes already defined in the technical requirements. It does not introduce new codes, response payloads, operation names, or behavior. The cited requirements remain authoritative for applicability, context fields, transport, HTTP statuses, and partial/uncertain outcomes.

- `info`, `warning`, and `error` describe the applicable notification severity or operation outcome; HTTPS errors use the existing HTTP error envelope rather than a WebSocket result type.
- Item errors/rejections and interruption details are nested codes, not independent result types. In particular, skipped contacts do not turn a successfully processed import into an error.
- Shared codes are indexed once and can have different documented context fields in different operations. Multiple applicable WebSocket result codes follow RTCA027–RTCA029; independent notifications and HTTP errors retain their own envelopes.
- State-update types and numeric WebSocket close codes are not result/notification codes. See RTCA027, RTCA034, RTCD029 and RTSN015.
- Operation groups below refer to the specific applicability in the cited requirements, not every operation in a group indiscriminately.

## Authentication and HTTPS login

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `method-not-allowed` | error | HTTPS login (405) | Unsupported login method. | RTCA015 |
| `https-required` | error | HTTPS login (403) | Public HTTPS scheme cannot be established, directly or through a trusted proxy. | RTCA015, RTCA018 |
| `origin-not-allowed` | error | HTTPS login (403) | Request Origin is not authorized. | RTCA015, RTCA016 |
| `invalid-login-request` | error | HTTPS login (400) | Login input violates the contract. | RTCA015 |
| `invalid-protocol-version` | error | HTTPS login (400) | Protocol revision is absent or not a positive integer. | RTCA028 |
| `incompatible-protocol` | error | HTTPS login (409) | Valid client protocol revision differs from the server revision. | RTCA028 |
| `invalid-credentials` | error | HTTPS login (403) | Authentication rejected or email domain not configured. | RTCA009, RTCA017 |
| `authentication-blocked` | error | HTTPS login (429) | Client IP is temporarily blocked from authenticating. | RTCA017 |
| `imap-connection-failed` | error | HTTPS login (503) | Required IMAP connection cannot be established. | RTCA015 |
| `imap-unsupported-capabilities` | error | HTTPS login (503) | Required IMAP capabilities are unsupported. | RTCA015 |
| `imap-monitoring-failed` | error | HTTPS login (503) | Required CONDSTORE or NOTIFY monitoring setup fails. | RTCA015 |
| `global-session-limit-reached` | error | HTTPS login (503) | Global session capacity reached. | RTCA022 |
| `account-session-limit-reached` | error | HTTPS login (409) | Account session capacity reached. | RTCA022 |
| `login-persistence-failed` | error | HTTPS login (500) | Account registration or login metadata transaction failed. | RTCA015 |
| `internal-error` | error | HTTPS login (500) | Unexpected internal failure without an applicable specific error code. | RTCA015 |

## WebSocket protocol and execution

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `unknown-operation` | error | Unrecognized request (response operation: unknown) | Operation is unrecognized. | RTCA027 |
| `invalid-params` | error | Recognized WebSocket operations | Parameters violate the contract and no more specific code applies. | RTCA027 |
| `invalid-json` | error | Independent notification | Incoming JSON is malformed. | RTCA027 |
| `missing-operation` | error | Independent notification | Request lacks an operation name. | RTCA027 |
| `invalid-message-type` | error | Independent notification | Root message type is absent or unrecognized. | RTCA027 |
| `invalid-context` | error | Context message; independent notification | Context message is invalid. | RTSN008 |
| `operation-queue-full` | error | Queued side-effecting operations | Queue capacity prevents acceptance. | RTCA033 |
| `operation-queue-timeout` | error | Queued side-effecting operations | Maximum waiting time expires before execution starts. | RTCA033 |
| `new-mail` | info | Independent notification | New mail has been reliably confirmed. | RTSN008 |

## Account and contacts

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `account-deletion-failed` | error | delete_account | Account deletion transaction failed. | RTDS006 |
| `sender-identity-not-found` | error | update_sender_identity, delete_sender_identity, send_message, save_draft | Identity is absent or does not belong to the authenticated account. | RTDS010, RTCD033 |
| `default-identity-required` | error | update_sender_identity, delete_sender_identity | Attempt to remove or clear the current default identity. | RTDS010 |
| `invalid-sender-identity` | error | create_sender_identity, update_sender_identity | Invalid identity parameters. | RTDS010 |
| `contact-not-found` | error | update_contact, delete_contact | Contact is absent or belongs to another account. | RTDS014 |
| `invalid-contact` | error | create_contact, update_contact | Invalid contact parameters. | RTDS014 |
| `contact-name-already-exists` | error | create_contact, update_contact | Name belongs to another contact in the account. | RTDS014 |
| `missing-name` | Item rejection | import_contacts (skipped) | Imported contact lacks a required name. | RTDS014 |
| `missing-email` | Item rejection | import_contacts (skipped) | Imported contact lacks a valid email address. | RTDS014 |
| `invalid-base64` | error | import_contacts | Supplied content is not valid Base64. | RTDS014 |
| `invalid-vcard` | error | import_contacts | Decoded content is not a processable vCard. | RTDS014 |
| `contacts-export-failed` | error | export_contacts | vCard generation failed. | RTDS014 |
| `invalid-email` | error | add_trusted_sender, send_message, save_draft | Supplied email address is invalid. | RTDS015, RTCD033 |
| `trusted-sender-already-exists` | error | add_trusted_sender | Address is already authorized. | RTDS015 |
| `trusted-sender-not-found` | error | delete_trusted_sender | Record is absent or belongs to another account. | RTDS015 |

## Preferences and special-folder configuration

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `invalid-key` | Item error | set_client_preferences | Preference key is empty or contains prohibited characters. | RTDS035 |
| `preference-key-too-long` | Item error | set_client_preferences | Preference key exceeds the character limit. | RTDS035 |
| `preference-value-too-large` | Item error | set_client_preferences | Serialized JSON value exceeds the byte limit. | RTDS035 |
| `client-limit-reached` | error | set_client_preferences | New client registration cannot be created or rotated. | RTDS036 |
| `preferences-partially-reset` | warning | reset_user_preferences | Some eligible preferences were reset and others failed. | RTDS038 |
| `preferences-not-reset` | error | reset_user_preferences | No eligible preference could be reset due to failures. | RTDS038 |
| `preferences-partially-saved` | warning | set_user_preferences, set_client_preferences | Only some entries were saved. | RTDS038 |
| `preferences-not-saved` | error | set_user_preferences, set_client_preferences | No entries were saved due to validation failures. | RTDS038 |
| `unknown-preference` | Item error | set_user_preferences | Account-wide preference is unrecognized. | RTDS038 |
| `invalid-type` | Item error | set_user_preferences; invalid-contact field details | Value has incorrect type. | RTDS038, RTDS014 |
| `invalid-value` | Item error | set_user_preferences; invalid-contact field details | Value violates its validation rules. | RTDS038, RTDS014, RTGS018 |
| `preferences-read-failed` | error | HTTPS login (500); get_user_preferences, get_client_preferences | Required preferences could not be retrieved or resolved. | RTCA015, RTDS038 |
| `preferences-write-failed` | error | set_user_preferences, set_client_preferences, reset_user_preferences | Changes could not be persisted. | RTDS038 |
| `preferences-limit-reached` | error / item error | set_client_preferences | Submitted-key or stored-key quota exceeded. | RTDS038 |
| `client-id-required` | error | get_client_preferences, set_client_preferences | No session-bound client identifier. | RTDS038 |
| `page-size-unavailable` | warning | Authenticated WebSocket after login | Saved account page size outside current administrative bounds; effective default used. No data. | RTGS005 |
| `special-folder-unavailable` | warning; applicable operation result | Independent detection; explicit operations under role-resolution rules | Effective role cannot resolve to a valid unique mailbox. | RTGS015–RTGS016 |
| `special-folders-partially-reset` | warning | reset_special_folders | Only some roles were reset. | RTGS019 |
| `special-folders-not-reset` | error | reset_special_folders | No requested role could be reset. | RTGS019 |
| `special-folder-default-unavailable` | Item error | reset_special_folders | No valid default for a rejected role. | RTGS019 |
| `special-folders-update-failed` | warning | rename_folder, move_folder, delete_folder | Confirmed IMAP changes but affected mappings could not be persisted. | RTRM004–RTRM005 |

## Folder inventory, quota and folder operations

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `folder-status-incomplete` | warning | get_folder_tree; automatic refresh | Complete hierarchy obtained but some STATUS queries failed. | RTRM001, RTSN005 |
| `folder-tree-retrieval-failed` | error | HTTPS login (503); get_folder_tree; automatic refresh | Required mailbox inventory or complete hierarchy cannot be retrieved. | RTCA015, RTRM001 |
| `quota-retrieval-failed` | error | get_quota; automatic refresh | Quota retrieval failed. | RTRM002 |
| `invalid-folder-name` | error | create_folder, rename_folder, move_folder (where name supplied) | Invalid folder name. | RTRM003–RTRM004 |
| `folder-parent-not-found` | error | create_folder, rename_folder, move_folder | Requested parent does not exist. | RTRM003–RTRM004 |
| `folder-parent-not-allowed` | error | create_folder, rename_folder, move_folder | Parent does not permit subfolders. | RTRM003–RTRM004 |
| `folder-already-exists` | error | create_folder, rename_folder, move_folder | Target path is occupied before execution. | RTRM003–RTRM004 |
| `folder-creation-failed` | error | create_folder | Creation confirmed failed. | RTRM003 |
| `folder-creation-uncertain` | error | create_folder | Creation outcome cannot be verified. | RTRM003 |
| `folder-protected` | error | rename_folder, move_folder, delete_folder | Attempt to rename, move or delete INBOX itself. | RTRM004–RTRM005 |
| `invalid-folder-destination` | error | move_folder, move_messages; applicable folder rename/move validation | Destination violates the operation's rules. | RTRM004, RTRM011 |
| `folder-rename-failed` | error | rename_folder | Rename confirmed failed. | RTRM004 |
| `folder-rename-uncertain` | error | rename_folder | Rename outcome cannot be confirmed. | RTRM004 |
| `folder-move-failed` | error | move_folder | Folder movement confirmed failed. | RTRM004 |
| `folder-move-uncertain` | error | move_folder | Folder movement outcome cannot be confirmed. | RTRM004 |
| `recursive-folder-deletion-not-allowed` | error | delete_folder | Recursive deletion prohibited. | RTRM005 |
| `special-folder-deletion-not-allowed` | error | delete_folder | Deletion of affected special folders prohibited. | RTRM005 |
| `nonempty-folder-deletion-not-allowed` | error | delete_folder | Deletion of nonempty folders prohibited. | RTRM005 |
| `folder-status-unavailable` | error | delete_folder | Folder contents cannot be reliably determined. | RTRM005 |
| `trash-in-deletion-scope` | error | delete_folder | Trash lies within deletion scope while delete_to_trash is enabled. | RTRM005 |
| `trash-unavailable` | error | delete_folder, delete_messages, delete_thread, empty_folder | Required Trash destination is unavailable or ineligible. | RTRM005, RTRM012 |
| `folder-emptying-failed` | error; interruption detail | delete_folder, empty_folder | Emptying failed. | RTRM005, RTRM012 |
| `folder-emptying-uncertain` | error; interruption detail | delete_folder, empty_folder | Emptying outcome cannot be established. | RTRM005, RTRM012 |
| `folder-deletion-failed` | error; interruption detail | delete_folder | Deletion confirmed failed. | RTRM005 |
| `folder-deletion-uncertain` | error; interruption detail | delete_folder | Deletion outcome cannot be established. | RTRM005 |
| `folder-deletion-incomplete` | warning | delete_folder | Confirmed changes but deletion not completely successful. | RTRM005 |

## Message retrieval and shared IMAP identity

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `folder-not-found` | error | Folder operations under RTRM004–RTRM006, message operations under RTRM008–RTRM014, composition; applicable automatic refreshes and HTTPS downloads | Referenced mailbox does not exist. | RTRM004–RTRM006, RTRM008–RTRM014, RTCD033 |
| `folder-not-selectable` | error | get_folder_messages; applicable automatic refreshes; message operations under RTRM008–RTRM013; composition; HTTPS downloads | Mailbox cannot be selected. | RTRM006, RTRM008–RTRM013, RTCD033 |
| `uidvalidity-mismatch` | error | Identity-based message operations under RTRM008–RTRM013; composition; HTTPS downloads | Supplied UIDVALIDITY differs from current mailbox generation. | RTRM008–RTRM013, RTCD033 |
| `message-not-found` | error | Identity-based message operations under RTRM008–RTRM013; composition; HTTPS downloads | Referenced message does not exist. | RTRM008–RTRM013, RTCD033 |
| `folder-list-failed` | error | get_folder_messages; automatic refresh | Listing cannot be retrieved. | RTRM006 |
| `thread-counters-incomplete` | warning | get_folder_messages; automatic refresh | Cross-folder conversation counters cannot all be established. | RTRM007 |
| `message-read-failed` | error | read_message | Message could not be retrieved. | RTRM008 |
| `headers-read-failed` | error | read_headers | Original headers could not be retrieved. | RTRM008 |
| `thread-not-supported` | error | read_thread, set_thread_flags, delete_thread, mark_thread_as_spam, mark_thread_as_not_spam | Required THREAD=REFS capability unavailable. | RTRM009–RTRM010, RTRM012–RTRM013 |
| `thread-read-failed` | error | read_thread | Conversation could not be retrieved. | RTRM009 |
| `thread-read-incomplete` | warning | read_thread | Only part of the conversation could be retrieved. | RTRM009 |
| `invalid-download-request` | error | HTTPS downloads (400) | Invalid download parameters. | RTRM008 |
| `invalid-session` | error | HTTPS downloads (401) | Session is invalid. | RTRM008 |
| `attachment-not-found` | error / item error | HTTPS attachment download (404); send_message, save_draft | Requested MIME section does not exist or is unavailable as an attachment. | RTRM008, RTCD008 |
| `message-download-failed` | error | HTTPS original-message download (500) | Original-message retrieval failed. | RTRM008 |
| `attachment-download-failed` | error | HTTPS attachment download (500) | Attachment retrieval failed. | RTRM008 |

## Message changes and spam classification

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `message-flags-update-incomplete` | warning | set_message_flags, set_thread_flags, mark_folder_as_read | Only some requested flag states confirmed. | RTRM010 |
| `message-flags-update-failed` | error | set_message_flags, set_thread_flags, mark_folder_as_read | Flag update or required target discovery failed. | RTRM010 |
| `message-flags-update-uncertain` | error | set_message_flags, set_thread_flags, mark_folder_as_read | Flag update outcome cannot be established. | RTRM010 |
| `folder-destination-not-found` | error | move_messages | Destination folder does not exist. | RTRM011 |
| `message-move-not-supported` | error | move_messages, mark_as_spam, mark_thread_as_spam, mark_as_not_spam, mark_thread_as_not_spam | Neither approved move mechanism is supported. | RTRM011, RTRM013 |
| `message-move-incomplete` | warning | move_messages, mark_as_spam, mark_thread_as_spam, mark_as_not_spam, mark_thread_as_not_spam | Some moves or copies confirmed but operation incomplete. | RTRM011, RTRM013 |
| `message-move-failed` | error | move_messages, mark_as_spam, mark_thread_as_spam, mark_as_not_spam, mark_thread_as_not_spam | Required moves or target discovery failed. | RTRM011, RTRM013 |
| `message-move-uncertain` | error | move_messages, mark_as_spam, mark_thread_as_spam, mark_as_not_spam, mark_thread_as_not_spam | Move outcome cannot be established. | RTRM011, RTRM013 |
| `message-deletion-not-supported` | error | delete_messages, delete_thread, empty_folder | Server lacks the required deletion mechanism. | RTRM012 |
| `message-deletion-incomplete` | warning | delete_messages, delete_thread, empty_folder | Some deletions or copies confirmed but operation incomplete. | RTRM012 |
| `message-deletion-failed` | error | delete_messages, delete_thread | Deletion or target discovery failed without confirmed changes. | RTRM012 |
| `message-deletion-uncertain` | error | delete_messages, delete_thread | Deletion outcome cannot be established. | RTRM012 |
| `sent-unavailable` | error | mark_as_spam, mark_thread_as_spam | Required Sent mailbox unavailable or ineligible. | RTRM013 |
| `junk-unavailable` | error | mark_as_spam, mark_thread_as_spam, mark_as_not_spam, mark_thread_as_not_spam | Required Junk mailbox unavailable or ineligible. | RTRM013 |
| `inbox-unavailable` | error | mark_as_not_spam, mark_thread_as_not_spam | INBOX unavailable or ineligible as a destination. | RTRM013 |

## Advanced search

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `search-scope-required` | error | search | Missing or empty mailbox scope. | RTRM014 |
| `invalid-search-criteria` | error | search; applicable regeneration validation | Search criteria invalid. | RTRM014 |
| `search-limit-exceeded` | error | search, search_page | Search-processing limit would be exceeded. | RTRM014 |
| `search-failed` | error | search, search_page | All attempted selectable mailbox searches failed. | RTRM014 |
| `search-not-available` | error | search_page | No active search definition. | RTRM014 |
| `search-incomplete` | warning | search, search_page (new execution or regeneration) | Partial mailbox-search failure. | RTRM014 |

## Composition, drafts and SMTP

| Code | Type | Operation or context | Meaning | Requirement |
| --- | --- | --- | --- | --- |
| `invalid-composition-mode` | error | send_message, save_draft | Invalid composition mode. | RTCD033 |
| `recipients-required` | error | send_message | No recipient specified. | RTCD033 |
| `invalid-header-value` | error | send_message, save_draft | Header value contains prohibited characters. | RTCD033 |
| `original-message-required` | error | send_message, save_draft | Required original-message reference missing. | RTCD033 |
| `message-not-draft` | error | send_message, save_draft | Referenced draft lacks the Draft flag. | RTCD033 |
| `file-validation-failed` | error | send_message, save_draft | One or more file validation or retrieval failures. | RTCD008 |
| `invalid-file-source` | Item error | send_message, save_draft | Invalid file source. | RTCD008 |
| `invalid-file-content` | Item error | send_message, save_draft | Invalid Base64 content. | RTCD008 |
| `attachment-retrieval-failed` | Item error | send_message, save_draft | IMAP file retrieval failed. | RTCD008 |
| `attachment-too-large` | Item error | send_message, save_draft | File exceeds per-file limit. | RTCD008 |
| `duplicate-cid` | Item error | send_message, save_draft | Embedded-resource CID is duplicated. | RTCD008 |
| `message-too-large` | error | send_message, save_draft | Generated MIME message exceeds administrative limit. | RTCD024 |
| `drafts-unavailable` | error | save_draft | No valid effective drafts mailbox. | RTCD028 |
| `draft-save-failed` | error | save_draft | Draft storage failed. | RTCD028 |
| `draft-save-uncertain` | error | save_draft | Draft storage outcome cannot be confirmed. | RTCD028 |
| `draft-identity-unavailable` | error | save_draft | Stored draft identity cannot be recovered unambiguously. | RTCD028 |
| `smtp-connection-failed` | error | send_message | SMTP communication failed. | RTCD034 |
| `smtp-tls-failed` | error | send_message | SMTP TLS negotiation or certificate validation failed. | RTCD034 |
| `smtp-authentication-failed` | error | send_message | SMTP authentication failed. | RTCD034 |
| `smtp-sender-rejected` | error | send_message | SMTP envelope sender rejected. | RTCD034 |
| `smtp-recipients-rejected` | warning / error | send_message | Confirmed partial acceptance / all recipients rejected, respectively. | RTCD027, RTCD034 |
| `smtp-message-too-large` | error | send_message | Message exceeds SMTP server size limit. | RTCD024, RTCD034 |
| `smtp-message-rejected` | error | send_message | SMTP rejected the message for another reason. | RTCD034 |
| `smtp-utf8-unsupported` | error | send_message | Required SMTPUTF8 unavailable. | RTCD034 |
| `smtp-delivery-uncertain` | error | send_message | SMTP acceptance cannot be confirmed. | RTCD023, RTCD034 |
| `sent-copy-save-failed` | warning | send_message | Sent-message copy could not be stored. | RTCD018, RTCD035 |
| `draft-delete-failed` | warning | send_message, save_draft | Previous draft could not be removed following confirmed primary success. | RTCD017, RTCD019, RTCD035 |
| `original-answered-update-failed` | warning | send_message | Original message could not be marked answered. | RTCD020, RTCD035 |
| `original-forwarded-update-failed` | warning | send_message | Original message could not be marked forwarded. | RTCD020, RTCD035 |

