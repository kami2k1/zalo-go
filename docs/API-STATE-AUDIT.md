# API and state audit

Audit date 2026-12-27. The static route crosscheck found all 421 core route strings in the extracted PC bundle. This document covers the state and payload contracts that route-name matching cannot detect.

## Fixed findings

### Delete conversation used the wrong message watermark

- Official PC builds `objDel` with separate `cliMsgId` and `globalMsgId`, then sends command `11778` for direct chats or `11835` for groups.
- The app passed one `LastID` to the core wrapper. The wrapper copied that value into both fields.
- A row can have different `LastClientID` and `LastGlobalID`, so the server could accept the request without deleting through the intended watermark.
- `MessageService.DeleteConversationWithIDs` and `GroupService.DeleteConversationWithIDs` now preserve both IDs. The UI uses `Row.LastClientID` and `Row.LastGlobalID` with fallback only when one is absent.
- The successful callback now flushes and clears local history, unread checkpoints, cloud segments and thread keys, hides the stable row, clears the draft, and moves selection.

### Leaving a group did not remove the row from the visible list

- The leave route and payload already matched command `11189` with `grids`, `silent`, `language` and `imei`.
- `markLeft` updated the stable store slot, but `groupView.filter` did not exclude `Row.Left`.
- Visible filtering now removes departed rows while retaining the stable slot for in-flight work.

### Seen status crossed an explicit message-ID boundary

- Receipt hydration can supply an explicit message ID or a timestamp-only cursor.
- The app applied `seenMaxTS` even when `seenMaxID` was present. A receipt for message A could therefore make a later message B appear seen when timestamps were out of order.
- Timestamp fallback is now used only when the corresponding cursor has no message ID. Per-reader cursors follow the same rule.

### Sticker suggestion was exposed only as picker APIs

- Core routes and command IDs were present for `11740`, `11741` and `11751`, but the composer never called them.
- The composer now debounces the last text token by 300 ms, cancels stale requests, ignores stale responses, renders up to nine results above the input and supports click, arrow keys and Enter.
- The existing setting `SuggestSticker` remains the gate. E2EE, hidden, departed and read-only threads do not query the suggestion API.

## Verified matches

- Leave group route and command match the extracted PC route table.
- Sticker suggestion route and command mapping match the extracted PC route table.
- Delete conversation route and command mapping match the extracted PC route table after the payload fix.
- Core contract tests decode the encrypted request and assert `cliMsgId`, `globalMsgId`, `grid` and command paths.

## Remaining limits

- No live account or phone was used. The audit uses extracted PC JavaScript, mock HTTP responses and SDL fixture tests.
- Server-side authorization, account-specific feature flags and E2EE delete behavior still require a real account test.
- The default running binary was not terminated or replaced during this audit.
