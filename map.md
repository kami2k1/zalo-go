# Bản đồ JS của Zalo PC và mã Go tương ứng

**4,373 file JS** trong hai thư mục upstream và study, gồm **2,869 nội dung khác nhau** theo SHA-256. Có **1,066 mốc trong 202 file**. Đã đọc hết JS của **75 file**, đọc một phần **127 file**. **4,110 file chưa rà**.

**Riêng 118 file gốc của Zalo PC 26.12.20** có 62 file đã đọc hết JS, 53 file đã đọc một phần và 3 file chưa đọc trực tiếp. Phép đếm này tách riêng bản đã định dạng lại và các module tách từ bản cũ.

Trong **202 file đã đọc trực tiếp**, 130 file có mốc bên ứng dụng hoặc core, 72 file chưa xác định được phần tương ứng và 113 file có test liên quan. Một file JS có thể chứa nhiều chức năng. Mỗi chức năng có thể đi qua nhiều file Go.

**[Tra từ file Go về JS](docs/JS-GO.md)** · [Tra bằng tên API](docs/API-CONTRACTS.tsv) · [Tra từ hàm core](https://github.com/kami2k1/zalo-api/blob/main/map.md)

Tìm tên JS, ID Webpack hoặc tên file Go bằng Ctrl+F. Chọn số mốc để xem dòng JS, hàm Go, test và sai khác. Với ô có +N, mở [bảng đầy đủ](docs/JS-FILES.tsv) rồi lọc cột source, direct_go hoặc direct_core. Xem thêm [từng đoạn đã đọc](docs/JS-EVIDENCE.md).

## Tra nhanh theo chức năng

| Chức năng | JS và vị trí | zalo-go | zalo-api | Test liên quan |
|---|---|---|---|---|
| [V1 · yêu cầu điện thoại](docs/JS-EVIDENCE.md#sync-9) | `study/pc-26.12.20/compact-app-pc.pretty.js:653725` | [internal/desktop/phone_transfer.go:4500](internal/desktop/phone_transfer.go#L4500) `PhoneTransferManager.requestTransferChunks` | [client/service_cloud.go:507](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go#L507) `CloudService.PullMobileMsg` | [internal/desktop/phone_transfer_test.go:798](internal/desktop/phone_transfer_test.go#L798) `TestPhoneTransferV1PullMobileAndCrossDBHappyPath` |
| [V1 · đổi mã hội thoại di động](docs/JS-EVIDENCE.md#sync-13) | `study/pc-26.12.20/compact-app-pc.pretty.js:653534` | [internal/desktop/transfer_v1_identity.go:22](internal/desktop/transfer_v1_identity.go#L22) `zaloTransferAPI.ResolveMobileIDs` | [client/service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/client/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs` | [internal/desktop/transfer_v1_identity_test.go:21](internal/desktop/transfer_v1_identity_test.go#L21) `TestV1MapOwnersSendersAndArchive` |
| [V1 · chọn bộ đọc](docs/JS-EVIDENCE.md#sync-32) | `study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js@104417` | [internal/desktop/transfer_v1_reader.go:197](internal/desktop/transfer_v1_reader.go#L197) `v1Process.unpack` | — | [internal/desktop/transfer_v1_reader_test.go:18](internal/desktop/transfer_v1_reader_test.go#L18) `TestInstalledV1ReaderReadOnly` |
| [V2 · phân loại sự kiện](docs/JS-EVIDENCE.md#sync-23) | `study/pc-26.12.20/pc-dist/lazy/main-startup.46483c35d71ca7a89063.js@2761717` | [internal/desktop/phone_transfer.go:3169](internal/desktop/phone_transfer.go#L3169) `PhoneTransferManager.HandleControlEvent` | [client/client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go#L1098) `isSyncTransferControl` | [internal/desktop/transfer_batch_test.go:9](internal/desktop/transfer_batch_test.go#L9) `TestV2FlexibleBatchAndInvalidControlDiagnostics` |
| [V2 · chờ sau xác nhận](docs/JS-EVIDENCE.md#sync-36) | `study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js@289221` | [internal/desktop/transfer_receive.go:137](internal/desktop/transfer_receive.go#L137) `PhoneTransferManager.waitPolicy` | [client/client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go#L1098) `isSyncTransferControl` | [internal/desktop/transfer_wait_test.go:48](internal/desktop/transfer_wait_test.go#L48) `TestV2BypassWithoutBatchHasBoundedWait` |
| [V2 · ghép mã nhóm trước khi yêu cầu tin](docs/JS-EVIDENCE.md#refresh-2) | `study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js@352339` | [internal/desktop/transfer_v2_groups.go:62](internal/desktop/transfer_v2_groups.go#L62) `knownV2Groups` | [client/service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go#L1059) `GroupService.ListV4` | [internal/desktop/transfer_v2_groups_test.go:207](internal/desktop/transfer_v2_groups_test.go#L207) `TestV2ConversationFiltersUnknownGroupsButRequestsDirectAndCloud` |
| [V2 · nhận diện đúng hội thoại và My Documents](docs/JS-EVIDENCE.md#refresh-10) | `study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker.80680317b79fefd9f122.js@11490309` | [internal/syncwire/v2.go:90](internal/syncwire/v2.go#L90) `Sync2Conversation.PartitionKey` | — | [internal/desktop/transfer_v2_identity_regression_test.go:13](internal/desktop/transfer_v2_identity_regression_test.go#L13) `TestV2PartitionRemovesExactlyOneNamespace` |
| [Lấy tin cuối theo hội thoại](docs/JS-EVIDENCE.md#sync-64) | `study/pc-26.12.20/compact-app-pc.pretty.js:654267` | [internal/desktop/profiles.go:234](internal/desktop/profiles.go#L234) `preloadLastMsgCursors` | [client/service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go#L31) `ConvService.GetLastMsgs` | [internal/desktop/offline_recovery_test.go:13](internal/desktop/offline_recovery_test.go#L13) `TestOfflineReloadCloseDuringPreviewRecoversGap` |
| [Đối soát mốc đọc từ máy chủ](docs/JS-EVIDENCE.md#sync-67) | `study/pc-26.12.20/compact-app-pc.pretty.js:654277` | [internal/desktop/unread.go:442](internal/desktop/unread.go#L442) `decodeUnreadLastSeen` | [client/service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go#L53) `ConvService.GetLastSeen` | [internal/desktop/unread_test.go:422](internal/desktop/unread_test.go#L422) `TestUnreadGetLastSeenHydration` |
| [Đã xem · nhóm](docs/JS-EVIDENCE.md#sync-74) | `study/pc-26.12.20/compact-app-pc.pretty.js:651173` | [internal/desktop/read_view.go:142](internal/desktop/read_view.go#L142) `network.focusedSeenView` | [client/service_group.go:847](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go#L847) `GroupService.MarkSeenV2` | [internal/desktop/desktop_sync_regression_test.go:161](internal/desktop/desktop_sync_regression_test.go#L161) `TestRestartUnreadAndVisibleGroupSeen` |
| [My Documents · đối chiếu lệnh xóa trên một thiết bị](docs/JS-EVIDENCE.md#controls-11) | `study/pc-26.12.20/compact-app-pc.pretty.js:626642` | [internal/desktop/document_controls.go:181](internal/desktop/document_controls.go#L181) `archive.RecordDocumentDeletes` | [model/history_control.go:36](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L36) `Message.DeleteTargets` | [internal/desktop/document_controls_test.go:214](internal/desktop/document_controls_test.go#L214) `TestMyDocumentsLiveDeleteAndReplayedOriginal` |
| [Ghim hội thoại · gửi thay đổi](docs/JS-EVIDENCE.md#sync-98) | `study/pc-26.12.20/compact-app-pc.pretty.js:459488` | [internal/desktop/actions.go:3198](internal/desktop/actions.go#L3198) `pinConversation` | [client/service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [internal/desktop/conversation_pins_test.go:83](internal/desktop/conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` |
| [Rời nhóm · hợp đồng 26.12.20](docs/JS-EVIDENCE.md#sync-91) | `study/pc-26.12.20/compact-app-pc.pretty.js:651453` | [internal/desktop/group_leave.go:446](internal/desktop/group_leave.go#L446) `showGroupDeparture` | [client/service_group.go:1434](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go#L1434) `GroupService.Leave` | [internal/desktop/group_leave_test.go:18](internal/desktop/group_leave_test.go#L18) `TestGroupLeaveFromPanelAndRestart` |
| [Xóa hội thoại nhóm](docs/JS-EVIDENCE.md#sync-96) | `study/pc-26.12.20/compact-app-pc.pretty.js:653862` | [internal/desktop/conversation_delete.go:20](internal/desktop/conversation_delete.go#L20) `deleteConversationRemote` | [client/service_group.go:785](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go#L785) `GroupService.DeleteConversationAt` | [internal/desktop/conversation_delete_test.go:15](internal/desktop/conversation_delete_test.go#L15) `TestDeleteConversationThroughConfirmationAndTransport` |
| [Tìm sticker theo từ khóa đang soạn](docs/JS-EVIDENCE.md#media-61) | `study/pc-26.12.20/compact-app-pc.pretty.js:650821` | [internal/desktop/sticker_suggestion.go:117](internal/desktop/sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [client/service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go#L246) `StickerService.SuggestStickers` | [internal/desktop/sticker_suggestion_test.go:125](internal/desktop/sticker_suggestion_test.go#L125) `TestStickerSuggestionDebounceAndStaleResultGuard` |
| [Ghim hội thoại · áp dụng thay đổi](docs/JS-EVIDENCE.md#sync-148) | `study/pc-26.12.20/pc-dist/lazy/main-startup.46483c35d71ca7a89063.js@648947` | [internal/desktop/sync.go:2362](internal/desktop/sync.go#L2362) `network.handleFinished` | — | [internal/inbox/pins_test.go:29](internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` |
| [Hiện dải khi chỉ có GIF](docs/JS-EVIDENCE.md#media-145) | `study/pc-26.12.20/compact-app-pc.pretty.js:767253` | [internal/desktop/sticker_suggestion.go:278](internal/desktop/sticker_suggestion.go#L278) `stickerSuggestionPoll` | [client/service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go#L246) `StickerService.SuggestStickers` | [internal/desktop/sticker_suggestion_gif_test.go:126](internal/desktop/sticker_suggestion_gif_test.go#L126) `TestStickerSuggestionGIFOnlyAndThreadGuard` |
| [Gửi GIF từ dải gợi ý](docs/JS-EVIDENCE.md#media-151) | `study/pc-26.12.20/compact-app-pc.pretty.js:445861` | [internal/desktop/sticker_suggestion.go:613](internal/desktop/sticker_suggestion.go#L613) `sendSuggestedItem` | [client/service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/client/service_message.go#L665) `MessageService.SendGIF` | [internal/desktop/sticker_suggestion_gif_test.go:187](internal/desktop/sticker_suggestion_gif_test.go#L187) `TestStickerSuggestionGIFDoesNotClearOnRejectedSend` |
| [Thứ tự thử các mức ảnh](docs/JS-EVIDENCE.md#media-74) | `study/pc-26.12.20/compact-app-pc.pretty.js:580993` | [internal/desktop/photo_preview_cache.go:194](internal/desktop/photo_preview_cache.go#L194) `photoPreviewSources` | — | [internal/desktop/photo_album_sdl_test.go:319](internal/desktop/photo_album_sdl_test.go#L319) `TestPhotoFallbackFlagAndNestedSources` |
| [Vừa khung khi mở hoặc xoay ảnh](docs/JS-EVIDENCE.md#viewer-15) | `study/pc-26.12.20/compact-app-pc.pretty.js:320514` | [internal/desktop/photo_viewer_layout.go:21](internal/desktop/photo_viewer_layout.go#L21) `fitViewerImage` | — | [internal/desktop/photo_viewer_parity_test.go:93](internal/desktop/photo_viewer_parity_test.go#L93) `TestViewerNoImplicitUpscaleSDL` |
| [Bấm biểu tượng lỗi để tải lại ảnh](docs/JS-EVIDENCE.md#viewer-9) | `study/pc-26.12.20/compact-app-pc.pretty.js:318779` | [internal/desktop/photo_viewer.go:3284](internal/desktop/photo_viewer.go#L3284) `photoViewer.click` | — | [internal/desktop/photo_viewer_parity_test.go:28](internal/desktop/photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` |
| [Phím tắt chụp màn hình](docs/JS-EVIDENCE.md#media-15) | `study/main/main/j6F3.js:433` | [internal/desktop/events.go:1700](internal/desktop/events.go#L1700) `keyWithModsAlt` | — | [internal/desktop/screenshot_actions_test.go:53](internal/desktop/screenshot_actions_test.go#L53) `TestScreenshotModeAndSidebarKeepAccountChoice` |
| [Trình ảnh · duyệt hai phía quanh ảnh đang mở](docs/JS-EVIDENCE.md#renderer-5) | `study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker.80680317b79fefd9f122.js@10181977` | [internal/desktop/photo_viewer.go:1788](internal/desktop/photo_viewer.go#L1788) `photoViewer.neighborEntries` | — | [internal/desktop/photo_neighbors_test.go:65](internal/desktop/photo_neighbors_test.go#L65) `TestPhotoOldAnchorStillHasBothNeighborsAfterSwitchingThreads` |
| [Nhận dạng chữ · giao diện gọi OCR](docs/JS-EVIDENCE.md#native-16) | `study/pc-26.12.20/main-dist/preload-render.js@1220134` | [internal/desktop/photo_ocr_backend.go:23](internal/desktop/photo_ocr_backend.go#L23) `preparePhotoOCR` | — | [internal/desktop/ptv_p6c_test.go:166](internal/desktop/ptv_p6c_test.go#L166) `TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop` |
| [Thẻ Zinstant V1 · dữ liệu riêng cho PC](docs/JS-EVIDENCE.md#chunks-6) | `study/pc-26.12.20/pc-dist/lazy/19.ce0771912f8d280a7011.js@728` | [internal/inbox/card.go:2368](internal/inbox/card.go#L2368) `TemplateCard.applyZinstantV1` | — | [internal/inbox/zinstant_pc_test.go:30](internal/inbox/zinstant_pc_test.go#L30) `TestZinstantV1PCItemOnly` |
| [Đồng bộ V1 · tách trích dẫn khỏi tin trả lời](docs/JS-EVIDENCE.md#renderer-42) | `study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js@87957` | [internal/desktop/transfer_v1_rows.go:530](internal/desktop/transfer_v1_rows.go#L530) `v1Row.entry` | — | [internal/desktop/transfer_v1_quote_expiry_test.go:14](internal/desktop/transfer_v1_quote_expiry_test.go#L14) `TestV1QuoteExpiryArchive` |
| [Đồng bộ V2 · thời hạn riêng của nội dung trích dẫn](docs/JS-EVIDENCE.md#renderer-39) | `study/pc-26.12.20/pc-dist/sync-v2-sub-worker.8d29812a9ec1789a3a18.js@1076183` | [internal/syncwire/v2.go:1147](internal/syncwire/v2.go#L1147) `unmarshalSync2Quote` | — | [internal/desktop/sync_v2_quote_expiry_test.go:14](internal/desktop/sync_v2_quote_expiry_test.go#L14) `TestSyncV2QuoteExpiryArchive` |
| [Chụp màn hình · phím toàn hệ thống và cửa sổ đích](docs/JS-EVIDENCE.md#native-8) | `study/pc-26.12.20/main-dist/main.js@3370310` | [internal/desktop/screenshot_hotkeys_windows.go:69](internal/desktop/screenshot_hotkeys_windows.go#L69) `winScreenshotKeys.init` | — | [internal/desktop/screenshot_hotkeys_windows_test.go:122](internal/desktop/screenshot_hotkeys_windows_test.go#L122) `TestWinScreenshotHotkeyHiddenSDL` |
| [Thu nhỏ đúng cửa sổ](docs/JS-EVIDENCE.md#desktop-13) | `study/main/compact-app/FEqq.js:12` | [internal/desktop/desktop.go:767](internal/desktop/desktop.go#L767) `sdlWindowHost.Minimize` | — | [internal/desktop/window_caption_test.go:136](internal/desktop/window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI` |
| [Menu khay hệ thống](docs/JS-EVIDENCE.md#desktop-25) | `study/main/compact-app/j6F3.js:2006` | [internal/desktop/desktop.go:992](internal/desktop/desktop.go#L992) `desktopManager.buildTrayMenu` | — | [internal/desktop/desktop_test.go:399](internal/desktop/desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` |
| [Chia sẻ màn hình trong cuộc gọi nhóm](docs/JS-EVIDENCE.md#desktop-137) | `study/pc-26.12.20/compact-app-pc.pretty.js:652623` | [internal/desktop/screen_share_transition.go:196](internal/desktop/screen_share_transition.go#L196) `callState.runScreenChange` | [client/service_call.go:430](https://github.com/kami2k1/zalo-api/blob/main/client/service_call.go#L430) `CallService.GroupCallShareScreen` | [internal/desktop/screen_share_transition_test.go:42](internal/desktop/screen_share_transition_test.go#L42) `TestScreenShareAsyncRechecksSourceBeforeFirstPacket` |
| [Báo trạng thái camera và mic](docs/JS-EVIDENCE.md#desktop-134) | `study/pc-26.12.20/compact-app-pc.pretty.js:652589` | [internal/desktop/calls.go:264](internal/desktop/calls.go#L264) `zaloCallTransport.GetInfo` | [client/service_call.go:422](https://github.com/kami2k1/zalo-api/blob/main/client/service_call.go#L422) `CallService.GetInfo` | [internal/desktop/calls_test.go:618](internal/desktop/calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` |
| [Ghim tin · định vị bằng mã máy gửi](docs/JS-EVIDENCE.md#pc32-pins-10) | `study/pc-26.12.20/compact-app-pc.pretty.js:470587` | [internal/desktop/actions.go:4498](internal/desktop/actions.go#L4498) `openPinnedTopicItem` | — | [internal/desktop/pinned_client_jump_test.go:45](internal/desktop/pinned_client_jump_test.go#L45) `TestPinnedClientJumpPast256AfterImport` |
| [Ghim tin · khi thiếu bản gốc](docs/JS-EVIDENCE.md#history-search-notifications-24) | `study/pc-26.12.20/compact-app-pc.pretty.js:470569` | [internal/desktop/shared_board.go:1733](internal/desktop/shared_board.go#L1733) `pinnedTopicItem` | — | [internal/desktop/pin_fallback_test.go:38](internal/desktop/pin_fallback_test.go#L38) `TestPinFallbackPreviewWhenNoArchivedTarget` |
| [Đồng bộ · nối trang sau khi nhập](docs/JS-EVIDENCE.md#history-search-notifications-20) | `study/pc-26.12.20/compact-app-pc.pretty.js:644047` | [internal/desktop/transfer_page_window.go:66](internal/desktop/transfer_page_window.go#L66) `keepArchiveHead` | — | [internal/desktop/transfer_page_gap_test.go:37](internal/desktop/transfer_page_gap_test.go#L37) `TestTransferredHistoryDoesNotConnectOldRAMAcrossImportedGap` |
| [Tìm trong chat · khớp cụm từ và tiền tố](docs/JS-EVIDENCE.md#history-search-notifications-12) | `study/pc-26.12.20/main-dist/preload-shared-worker.js@1632003` | [internal/search/terms.go:29](internal/search/terms.go#L29) `Terms.Compile` | — | [internal/desktop/inchat_match_test.go:13](internal/desktop/inchat_match_test.go#L13) `TestInChatMatchesWordPrefixesAndAdjacentPhrase` |
| [Rời nhóm · kiểm tra phản hồi trước thao tác tiếp theo](docs/JS-EVIDENCE.md#pc32-group-gif-doc-11) | `study/pc-26.12.20/compact-app-pc.pretty.js:731323` | [internal/desktop/group_leave.go:511](internal/desktop/group_leave.go#L511) `showGroupDeparture` | [internal/httpclient/group_decision.go:26](https://github.com/kami2k1/zalo-api/blob/main/internal/httpclient/group_decision.go#L26) `groupDecisionHTTP` | [internal/desktop/group_leave_http_test.go:10](internal/desktop/group_leave_http_test.go#L10) `TestGroupDepartureUnconfirmedHTTPReplyKeepsConversation` |
| [Dải ảnh · giữ vị trí khi thêm trang cũ](docs/JS-EVIDENCE.md#pc32-gallery-13) | `study/pc-26.12.20/compact-app-pc.pretty.js:637275` | [internal/desktop/photo_viewer.go:1788](internal/desktop/photo_viewer.go#L1788) `photoViewer.neighborEntries` | — | [internal/desktop/photo_rail_updates_test.go:43](internal/desktop/photo_rail_updates_test.go#L43) `TestPhotoRailUpdatesPreserveVisibleItemAcrossHistoryPages` |

## Từ file gốc sang bản dễ đọc

Bảng này nối các file cùng nguồn, kể cả khi chỉ mới đọc một số module đã tách. Cột Go lấy theo những đoạn có ghi chú, không tự chuyển trạng thái cho cả gói.

| File gốc | Bản dễ đọc | Đoạn đã đọc | zalo-go | zalo-api |
|---|---|---:|---|---|
| `study/pc-26.12.20/pc-dist/compact-app-pc.8d29812a9ec1789a3a18.js` | `study/pc-26.12.20/compact-app-pc.pretty.js` | [534](docs/JS-EVIDENCE.md#continuity-2) | [internal/desktop/seen_retry.go](internal/desktop/seen_retry.go), [internal/desktop/outbound_activity.go](internal/desktop/outbound_activity.go), [internal/inbox/unread_receipts.go](internal/inbox/unread_receipts.go) +152 | [client/receipt_retry.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt_retry.go), [client/receipt.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt.go), [client/service_mobile_ids.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_mobile_ids.go) +30 |
| `upstream/main-dist/compact-app.js` | `study/main/compact-app/` | 54 | [internal/desktop/forward_dialog_ui.go](internal/desktop/forward_dialog_ui.go), [internal/desktop/popout_chat.go](internal/desktop/popout_chat.go), [internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go) +21 | [client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go) |
| `upstream/main-dist/main.js` | `study/main/main/` | 138 | [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go), [internal/desktop/popout_chat.go](internal/desktop/popout_chat.go) +32 | [client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go) |
| `upstream/main-dist/mainless-worker.js` | `study/analysis/main-worker-pretty.js` | 0 | — | — |
| `upstream/main-dist/migration.js` | `study/main/migration/` | 13 | [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/run.go](internal/desktop/run.go) | — |
| `upstream/pc-dist/compact-app-pc.f32c58b63b6f4273a8a4.js` | `study/renderer/compact-app-pc.pretty.js` | [12](docs/JS-EVIDENCE.md#sync-68) | [internal/desktop/unread.go](internal/desktop/unread.go), [internal/desktop/sync.go](internal/desktop/sync.go), [internal/desktop/message_info_status.go](internal/desktop/message_info_status.go) +4 | [client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go), [client/service_message.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_message.go), [client/service_group.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go) |
| `upstream/pc-dist/mainless-worker.f32c58b63b6f4273a8a4.js` | `study/analysis/worker-pretty.js` | 0 | — | — |

## File gốc 26.12.20 chưa đọc trực tiếp

- `study/pc-26.12.20/debug-guard.js` · Chưa rà
- `study/pc-26.12.20/pc-dist/libs/libsignal-protocol.static.js` · Chưa rà
- `study/pc-26.12.20/pc-dist/trust-worker.8d29812a9ec1789a3a18.js` · Chưa rà

## Tìm đường gọi giữa các module

[Bảng phụ thuộc Webpack](docs/JS-IMPORTS.tsv) ghi 10,693 liên kết require tĩnh giữa 4,132 module. Lọc theo source, xem requires_ids để biết module này nạp những ID nào, required_by_ids để xem module nào nạp nó, và reviewed_neighbors để tìm file bên cạnh đã đọc đoạn. Mỗi ID chỉ có nghĩa trong cùng gói main, compact-app hoặc migration. Quan hệ nạp file không đủ để xác nhận hành vi hoặc gán một file Go.

## Mức kiểm tra

- **Đã đọc hết JS** có ghi chú cho đúng đường dẫn và [SHA-256 của file](tools/js_complete.tsv). Mức này chỉ tính phần JS trong file, chưa bao gồm module được nạp, thư viện native hoặc việc chạy thử tính năng.
- **Đã đọc đoạn** có mốc JS và nhận xét cụ thể. Một file có thể chứa nhiều chức năng chưa rà.
- **Trùng đoạn** có nội dung cả file trùng SHA-256 với một file đã đọc đoạn. Cần kiểm tra đường gọi riêng.
- **Khớp API** chỉ tìm thấy chuỗi đường dẫn API trùng trong mã. Chưa xác minh tham số, quyền hoặc cách giao diện gọi. Xem [bảng lời gọi](docs/API-CONTRACTS.tsv) và lọc cột classification theo `unknown_verb` để tìm phương thức HTTP còn thiếu bằng chứng.
- **Chưa rà** chưa có mốc hoặc đường dẫn API đã đối chiếu. **Rỗng** có 0 byte. Dấu — là chưa xác định.

Các cột Go ưu tiên mốc đọc trực tiếp. Nhãn **Bản tách** chỉ mốc ở bản dễ đọc hoặc module con. Nhãn **Trùng** chỉ mốc ở file giống từng byte. Nhãn **API** chỉ ứng viên tìm theo đường dẫn. Trong TSV, direct_go và direct_core là vị trí đọc trực tiếp, derived_go và derived_core là của bản tách, route_go và route_core là ứng viên qua đường dẫn. Cột go và core gộp các mốc trực tiếp hoặc trùng với ứng viên API. Cột gốc, bản khác phiên bản, file trùng, SHA-256, tất cả test và API nằm trong [JS-FILES.tsv](docs/JS-FILES.tsv). Tên giống nhau giữa hai phiên bản chỉ giúp tìm file để so sánh.

## Số liệu theo nguồn

| Nguồn | File | Đã đọc đoạn | Trùng đoạn | Khớp API | Chưa rà | Rỗng | Đã đọc hết JS |
|---|---:|---:|---:|---:|---:|---:|---:|
| Bản định dạng lại | 4 | 2 | 0 | 0 | 2 | 0 | 0 |
| Webpack compact-app | 1918 | 24 | 14 | 0 | 1865 | 13 | 2 |
| Webpack main | 1827 | 40 | 2 | 0 | 1764 | 14 | 7 |
| Webpack migration | 390 | 5 | 0 | 0 | 381 | 0 | 4 |
| Zalo PC 26.12.20 | 118 | 53 | 0 | 0 | 3 | 0 | 62 |
| Zalo PC 26.10.20 | 116 | 3 | 15 | 3 | 95 | 0 | 0 |
| Tổng | 4373 | 127 | 31 | 3 | 4110 | 27 | 75 |

## Cách duy trì

Các bản JS được giữ trên máy phát triển. Repo chỉ lưu chỉ mục cùng nhận xét và vị trí đối chiếu. Thêm mốc vào [tools/js_evidence](tools/js_evidence) sau khi đọc cả hai phía. Khi đã đọc toàn bộ một file, ghi thêm đường dẫn, SHA-256 và phạm vi trong [js_complete.tsv](tools/js_complete.tsv). Nếu nội dung file thay đổi, phải rà lại hoặc bỏ dòng xác nhận cũ. Số dòng bắt đầu từ 1, còn @ tính từ ký tự 0. Tên hàm và khai báo Go lấy từ cú pháp tại đúng dòng đó. Chạy từ thư mục zalo-go với Python và Go khi có đủ hai bộ JS và core ở thư mục bên cạnh.

```powershell
python tools/js_map.py --root .. --core ../zalo-api --core-map
python tools/js_map.py --root .. --core ../zalo-api --core-map --check
```

## Từng file JS

Mỗi hàng là một đường dẫn vật lý. Ba bảng Webpack dùng ID từ bundle.json, kể cả khi tên file là .js. Các file định dạng lại có hàng riêng. Đường dẫn tính từ thư mục cha của zalo-go.

### Bản định dạng lại

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/analysis/main-worker-pretty.js`|—|Chưa rà|—|—|—|—|
|`study/analysis/worker-pretty.js`|—|Chưa rà|—|—|—|—|
|`study/pc-26.12.20/compact-app-pc.pretty.js`|—|Đã đọc đoạn|[internal/desktop/seen_retry.go](internal/desktop/seen_retry.go), [internal/desktop/outbound_activity.go](internal/desktop/outbound_activity.go), [internal/inbox/unread_receipts.go](internal/inbox/unread_receipts.go) +152|[client/receipt_retry.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt_retry.go), [client/receipt.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt.go), [client/service_mobile_ids.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_mobile_ids.go) +30|[534](docs/JS-EVIDENCE.md#continuity-2)|426|
|`study/renderer/compact-app-pc.pretty.js`|—|Đã đọc đoạn|[internal/desktop/unread.go](internal/desktop/unread.go), [internal/desktop/sync.go](internal/desktop/sync.go), [internal/desktop/message_info_status.go](internal/desktop/message_info_status.go) +4|[client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go), [client/service_message.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_message.go), [client/service_group.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go)|[12](docs/JS-EVIDENCE.md#sync-68)|426|

### Webpack compact-app

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/++DX.js`|`++DX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+2Bm.js`|`+2Bm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+6XX.js`|`+6XX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+70+.js`|`+70+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+B3J.js`|`+B3J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+BzL.js`|`+BzL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+ExH.js`|`+ExH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+IkF.js`|`+IkF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+KAc.js`|`+KAc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+U+z.js`|`+U+z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+VNs.js`|`+VNs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+Xmx.js`|`+Xmx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+Y8L.js`|`+Y8L`|Rỗng|—|—|—|—|
|`study/main/compact-app/+a6j.js`|`+a6j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+bpH.js`|`+bpH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+iTJ.js`|`+iTJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+kyM.js`|`+kyM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+oe+.js`|`+oe+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+pG.js`|`/+pG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+q96.js`|`+q96`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+s0g.js`|`+s0g`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+v1w.js`|`+v1w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+vB.js`|`/+vB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+xF/.js`|`+xF/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+ypH.js`|`+ypH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/+zQT.js`|`+zQT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0/QM.js`|`0/QM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/01J+.js`|`01J+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/01QI.js`|`01QI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/01iK.js`|`01iK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/02Rh.js`|`02Rh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/03A+.js`|`03A+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/03L0.js`|`03L0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/049t.js`|`049t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/05Su.js`|`05Su`|Chưa rà|—|—|—|—|
|`study/main/compact-app/05og.js`|`05og`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0Ake.js`|`0Ake`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0B28.js`|`0B28`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0BK2.js`|`0BK2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0CSc.js`|`0CSc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0DTg.js`|`0DTg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0Dky.js`|`0Dky`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0EaC.js`|`0EaC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0GbY.js`|`0GbY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0Grr.js`|`0Grr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0ILG.js`|`0ILG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0J5m.js`|`0J5m`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0K3V.js`|`0K3V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0Kvb.js`|`0Kvb`|Rỗng|—|—|—|—|
|`study/main/compact-app/0LLG.js`|`0LLG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0MlU.js`|`0MlU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0NzW.js`|`0NzW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0O4S.js`|`0O4S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0SSS.js`|`0SSS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0Tmm.js`|`0Tmm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0ZFL.js`|`0ZFL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0eef.js`|`0eef`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0mo+.js`|`0mo+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0obb.js`|`0obb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0p4.js`|`/0p4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0r+I.js`|`0r+I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0tRk.js`|`0tRk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0tek.js`|`0tek`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0yT8.js`|`0yT8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/0yx7.js`|`0yx7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1144.js`|`1144`|Chưa rà|—|—|—|—|
|`study/main/compact-app/128V.js`|`128V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/12fL.js`|`12fL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/14cR.js`|`14cR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/18td.js`|`18td`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1Ap1.js`|`1Ap1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1BPm.js`|`1BPm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1Ce+.js`|`1Ce+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1KIl.js`|`1KIl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1M1j.js`|`1M1j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1UUk.js`|`1UUk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1bAp.js`|`1bAp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1bwY.js`|`1bwY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1izf.js`|`1izf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1jOq.js`|`1jOq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1jhe.js`|`1jhe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1pet.js`|`1pet`|Đã đọc hết JS|[internal/desktop/forward_dialog_ui.go](internal/desktop/forward_dialog_ui.go)|—|[1](docs/JS-EVIDENCE.md#continuity-27)|—|
|`study/main/compact-app/1ppg.js`|`1ppg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1rYy.js`|`1rYy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1uat.js`|`1uat`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1vzR.js`|`1vzR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1xZ4.js`|`1xZ4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1ySu.js`|`1ySu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/1zRc.js`|`1zRc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2/Sm.js`|`2/Sm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/20K7.js`|`20K7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/21+H.js`|`21+H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/21kQ.js`|`21kQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/23r2.js`|`23r2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/25cM.js`|`25cM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/274U.js`|`274U`|Chưa rà|—|—|—|—|
|`study/main/compact-app/28Sj.js`|`28Sj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2CPU.js`|`2CPU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2DWE.js`|`2DWE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2FI6.js`|`2FI6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2Iqx.js`|`2Iqx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2K8J.js`|`2K8J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2KZ/.js`|`2KZ/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2LKJ.js`|`2LKJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2Lu3.js`|`2Lu3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2NuI.js`|`2NuI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2PnI.js`|`2PnI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2WTX.js`|`2WTX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2Wib.js`|`2Wib`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2X0m.js`|`2X0m`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2Y26.js`|`2Y26`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2YgE.js`|`2YgE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2ZVj.js`|`2ZVj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2e2t.js`|`2e2t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2fjn.js`|`2fjn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2gN3.js`|`2gN3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2lSo.js`|`2lSo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2oRo.js`|`2oRo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2ocd.js`|`2ocd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2sTB.js`|`2sTB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2tC6.js`|`2tC6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2v94.js`|`2v94`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2vBO.js`|`2vBO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2xh+.js`|`2xh+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/2ykv.js`|`2ykv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3/zD.js`|`3/zD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/32fw.js`|`32fw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/38ra.js`|`38ra`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3ASw.js`|`3ASw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3BRs.js`|`3BRs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3CCM.js`|`3CCM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3E1r.js`|`3E1r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3Fdi.js`|`3Fdi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3HS5.js`|`3HS5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3Hq/.js`|`3Hq/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3JDX.js`|`3JDX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3JnH.js`|`3JnH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3M73.js`|`3M73`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3Q1S.js`|`3Q1S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3V8J.js`|`3V8J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3YKu.js`|`3YKu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3Zc2.js`|`3Zc2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3aC2.js`|`3aC2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3dTn.js`|`3dTn`|Đã đọc đoạn|[internal/desktop/popout_chat.go](internal/desktop/popout_chat.go), [internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go) +1|—|[4](docs/JS-EVIDENCE.md#desktop-2)|—|
|`study/main/compact-app/3egv.js`|`3egv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3gAZ.js`|`3gAZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3jWV.js`|`3jWV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3lC6.js`|`3lC6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3mZS.js`|`3mZS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3oo.js`|`/3oo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3rD7.js`|`3rD7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3ryL.js`|`3ryL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3t1t.js`|`3t1t`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[4](docs/JS-EVIDENCE.md#desktop-5)|—|
|`study/main/compact-app/3tO9.js`|`3tO9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3xbP.js`|`3xbP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3y9D.js`|`3y9D`|Chưa rà|—|—|—|—|
|`study/main/compact-app/3yyI.js`|`3yyI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/41fb.js`|`41fb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/43XQ.js`|`43XQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/44Ds.js`|`44Ds`|Chưa rà|—|—|—|—|
|`study/main/compact-app/49sm.js`|`49sm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/49vF.js`|`49vF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4BKS.js`|`4BKS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4EzS.js`|`4EzS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4FDZ.js`|`4FDZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4Fvh.js`|`4Fvh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4IGy.js`|`4IGy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4JQ2.js`|`4JQ2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4KIH.js`|`4KIH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4M5b.js`|`4M5b`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4MRP.js`|`4MRP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4MV3.js`|`4MV3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4MXQ.js`|`4MXQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4Ng7.js`|`4Ng7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4Nnr.js`|`4Nnr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4UAn.js`|`4UAn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4W8N.js`|`4W8N`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4aTI.js`|`4aTI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4bvL.js`|`4bvL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4ch2.js`|`4ch2`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/4dK9.js`|`4dK9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4dM4.js`|`4dM4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4dOw.js`|`4dOw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4eKN.js`|`4eKN`|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-40)|—|
|`study/main/compact-app/4f7m.js`|`4f7m`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4gu/.js`|`4gu/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4kuk.js`|`4kuk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4nQL.js`|`4nQL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4opB.js`|`4opB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4s0M.js`|`4s0M`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4u4X.js`|`4u4X`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4uTw.js`|`4uTw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/4xfT.js`|`4xfT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5CD3.js`|`5CD3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5DYu.js`|`5DYu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5Dpc.js`|`5Dpc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5FGm.js`|`5FGm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5FLv.js`|`5FLv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5Lcj.js`|`5Lcj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5Mf1.js`|`5Mf1`|Rỗng|—|—|—|—|
|`study/main/compact-app/5NUA.js`|`5NUA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5QCG.js`|`5QCG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5U9b.js`|`5U9b`|Trùng đoạn|Trùng [internal/desktop/stickers.go](internal/desktop/stickers.go)|—|[1](docs/JS-EVIDENCE.md#media-42)|—|
|`study/main/compact-app/5VbW.js`|`5VbW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5WRQ.js`|`5WRQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5Z56.js`|`5Z56`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5e6q.js`|`5e6q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5hvy.js`|`5hvy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5jQd.js`|`5jQd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5kXv.js`|`5kXv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5l/R.js`|`5l/R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5otL.js`|`5otL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5pBZ.js`|`5pBZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5qNt.js`|`5qNt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5t13.js`|`5t13`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5twq.js`|`5twq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5wAm.js`|`5wAm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/5yyt.js`|`5yyt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6+QB.js`|`6+QB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/60ZI.js`|`60ZI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/61s5.js`|`61s5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/65M3.js`|`65M3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/68O6.js`|`68O6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6A67.js`|`6A67`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6B0Y.js`|`6B0Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6CuU.js`|`6CuU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6JJz.js`|`6JJz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6JNq.js`|`6JNq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6Jim.js`|`6Jim`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6Jqm.js`|`6Jqm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6LL1.js`|`6LL1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6LSI.js`|`6LSI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6Lm6.js`|`6Lm6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6Tm0.js`|`6Tm0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6VjU.js`|`6VjU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6Wuh.js`|`6Wuh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6YBh.js`|`6YBh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6cOH.js`|`6cOH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6cSt.js`|`6cSt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6gxp.js`|`6gxp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6i1E.js`|`6i1E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6ivO.js`|`6ivO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6nsY.js`|`6nsY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6pJz.js`|`6pJz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6pNU.js`|`6pNU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6rD8.js`|`6rD8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6rGo.js`|`6rGo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6sNl.js`|`6sNl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6sVZ.js`|`6sVZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6xEa.js`|`6xEa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/6zt4.js`|`6zt4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7+yl.js`|`7+yl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7/DV.js`|`7/DV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7/eM.js`|`7/eM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7/eu.js`|`7/eu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/75G/.js`|`75G/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/75pU.js`|`75pU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7BEM.js`|`7BEM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7BjC.js`|`7BjC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7C5Q.js`|`7C5Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7C8f.js`|`7C8f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ES9.js`|`7ES9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7FSS.js`|`7FSS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7FfU.js`|`7FfU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7G0M.js`|`7G0M`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7HXX.js`|`7HXX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7HdG.js`|`7HdG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7Ne3.js`|`7Ne3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ONp.js`|`7ONp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7QoZ.js`|`7QoZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7WL4.js`|`7WL4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ZiO.js`|`7ZiO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7a1n.js`|`7a1n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7aV9.js`|`7aV9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7aVv.js`|`7aVv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7cSL.js`|`7cSL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7gL2.js`|`7gL2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7hp0.js`|`7hp0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ikU.js`|`7ikU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7isL.js`|`7isL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7jJJ.js`|`7jJJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ngN.js`|`7ngN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7plT.js`|`7plT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7ubj.js`|`7ubj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7wvk.js`|`7wvk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/7xKq.js`|`7xKq`|Rỗng|—|—|—|—|
|`study/main/compact-app/8+mo.js`|`8+mo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8/+R.js`|`8/+R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8/YW.js`|`8/YW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/813Z.js`|`813Z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/84s5.js`|`84s5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/88j+.js`|`88j+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/89t2.js`|`89t2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8KBr.js`|`8KBr`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[2](docs/JS-EVIDENCE.md#media-128)|—|
|`study/main/compact-app/8Mgu.js`|`8Mgu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8Ml0.js`|`8Ml0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8OQS.js`|`8OQS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8R8l.js`|`8R8l`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8Unz.js`|`8Unz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8YnW.js`|`8YnW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8l/a.js`|`8l/a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8mBD.js`|`8mBD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8qJ3.js`|`8qJ3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8qo.js`|`/8qo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8rBd.js`|`8rBd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8sx3.js`|`8sx3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8uGy.js`|`8uGy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8y2q.js`|`8y2q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/8zvx.js`|`8zvx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/90AE.js`|`90AE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/93I0.js`|`93I0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Bc.js`|`/9Bc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Gw/.js`|`9Gw/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9IBd.js`|`9IBd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Nap.js`|`9Nap`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9O0R.js`|`9O0R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9OO9.js`|`9OO9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9OqN.js`|`9OqN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9PAm.js`|`9PAm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Rf8.js`|`9Rf8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Tvc.js`|`9Tvc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9V4/.js`|`9V4/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9XwD.js`|`9XwD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9Xyn.js`|`9Xyn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9aQm.js`|`9aQm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9aYe.js`|`9aYe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9aa.js`|`/9aa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9aqZ.js`|`9aqZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9bYW.js`|`9bYW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9ggG.js`|`9ggG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9iYi.js`|`9iYi`|Đã đọc đoạn|[internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go)|—|[2](docs/JS-EVIDENCE.md#desktop-8)|—|
|`study/main/compact-app/9ius.js`|`9ius`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9jfX.js`|`9jfX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9mFM.js`|`9mFM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9opm.js`|`9opm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9rRi.js`|`9rRi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9sgf.js`|`9sgf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9uVC.js`|`9uVC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9w.js`|`//9w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9wsR.js`|`9wsR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/9yfJ.js`|`9yfJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/A+xa.js`|`A+xa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/A3j4.js`|`A3j4`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/events.go](internal/desktop/events.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#desktop-9)|—|
|`study/main/compact-app/A6RG.js`|`A6RG`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/tray_windows.go](internal/desktop/tray_windows.go)|—|[3](docs/JS-EVIDENCE.md#desktop-10)|—|
|`study/main/compact-app/A6lu.js`|`A6lu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/A90E.js`|`A90E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/A9aV.js`|`A9aV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ACij.js`|`ACij`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ADpw.js`|`ADpw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AH6j.js`|`AH6j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AJMc.js`|`AJMc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AJmJ.js`|`AJmJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ALsQ.js`|`ALsQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AM7I.js`|`AM7I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AP2z.js`|`AP2z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AQ68.js`|`AQ68`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AU0.js`|`/AU0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AYnS.js`|`AYnS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AZz7.js`|`AZz7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Acu+.js`|`Acu+`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/Af8i.js`|`Af8i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AhDZ.js`|`AhDZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AkcA.js`|`AkcA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AmFa.js`|`AmFa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AqL6.js`|`AqL6`|Rỗng|—|—|—|—|
|`study/main/compact-app/AvWx.js`|`AvWx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/AvvY.js`|`AvvY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B/aH.js`|`B/aH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B0iT.js`|`B0iT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B4si.js`|`B4si`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B55N.js`|`B55N`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B6Q+.js`|`B6Q+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B7ZX.js`|`B7ZX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B8du.js`|`B8du`|Chưa rà|—|—|—|—|
|`study/main/compact-app/B9Yq.js`|`B9Yq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BEa3.js`|`BEa3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BG/A.js`|`BG/A`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BLcC.js`|`BLcC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BO5E.js`|`BO5E`|Đã đọc đoạn|[internal/desktop/photo_session.go](internal/desktop/photo_session.go)|—|[1](docs/JS-EVIDENCE.md#media-144)|—|
|`study/main/compact-app/BPsy.js`|`BPsy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BQH.js`|`/BQH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BUsq.js`|`BUsq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BVg3.js`|`BVg3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BeHJ.js`|`BeHJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bgp9.js`|`Bgp9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bi8H.js`|`Bi8H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bjqu.js`|`Bjqu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BkpZ.js`|`BkpZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bkv4.js`|`Bkv4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BoNM.js`|`BoNM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bs8V.js`|`Bs8V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Bvld.js`|`Bvld`|Chưa rà|—|—|—|—|
|`study/main/compact-app/BxQE.js`|`BxQE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ByF4.js`|`ByF4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/C/Cv.js`|`C/Cv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/C1yD.js`|`C1yD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/C9Dv.js`|`C9Dv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CAh.js`|`/CAh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CCLH.js`|`CCLH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CCM8.js`|`CCM8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CDI/.js`|`CDI/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CDcE.js`|`CDcE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CFXL.js`|`CFXL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CGkH.js`|`CGkH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CHYU.js`|`CHYU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CMMN.js`|`CMMN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CNzg.js`|`CNzg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CT8L.js`|`CT8L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CTPD.js`|`CTPD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CToL.js`|`CToL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CVww.js`|`CVww`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CWO.js`|`/CWO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CXIs.js`|`CXIs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CZFA.js`|`CZFA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CaN7.js`|`CaN7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cbgt.js`|`Cbgt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cbry.js`|`Cbry`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cei/.js`|`Cei/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cepn.js`|`Cepn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CgVK.js`|`CgVK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CjYj.js`|`CjYj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CjzT.js`|`CjzT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cl3U.js`|`Cl3U`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ClZL.js`|`ClZL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CoRJ.js`|`CoRJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cqa+.js`|`Cqa+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CtPB.js`|`CtPB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CuU2.js`|`CuU2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CwXs.js`|`CwXs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Cwc5.js`|`Cwc5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CzCL.js`|`CzCL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/CzQO.js`|`CzQO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D+M4.js`|`D+M4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D/8x.js`|`d/8x`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D/JM.js`|`D/JM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D05a.js`|`D05a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D1y2.js`|`D1y2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D5po.js`|`D5po`|Chưa rà|—|—|—|—|
|`study/main/compact-app/D6Dq.js`|`D6Dq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DA/T.js`|`DA/T`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DAxx.js`|`DAxx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DDad.js`|`DDad`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DGdo.js`|`DGdo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DI/x.js`|`DI/x`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DI11.js`|`DI11`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DIvz.js`|`DIvz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DKr+.js`|`DKr+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DLc/.js`|`DLc/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DOut.js`|`DOut`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DPsx.js`|`DPsx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DRiF.js`|`DRiF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DSRE.js`|`DSRE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DSU0.js`|`DSU0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DWs9.js`|`DWs9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DY6d.js`|`DY6d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DadK.js`|`DadK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Db3Y.js`|`Db3Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DcVv.js`|`DcVv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DfAL.js`|`DfAL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DfW2.js`|`DfW2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DjlP.js`|`DjlP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Dkky.js`|`Dkky`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DmL7.js`|`DmL7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Dmvi.js`|`Dmvi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DoHr.js`|`DoHr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Dozp.js`|`Dozp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DrZH.js`|`DrZH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DxQv.js`|`DxQv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/DzeH.js`|`DzeH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Dzi0.js`|`Dzi0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E+lV.js`|`E+lV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E+oP.js`|`E+oP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E0aj.js`|`E0aj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E1OP.js`|`E1OP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E2jh.js`|`E2jh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E4JC.js`|`E4JC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E5wI.js`|`E5wI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/E7+2.js`|`E7+2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EDx/.js`|`EDx/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EF7Y.js`|`EF7Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EHIF.js`|`EHIF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EL+l.js`|`EL+l`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ELcG.js`|`ELcG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EOdZ.js`|`EOdZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EOgW.js`|`EOgW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ERTm.js`|`ERTm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ERv0.js`|`ERv0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ETIr.js`|`ETIr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EXGp.js`|`EXGp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EYqZ.js`|`EYqZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ebs6.js`|`Ebs6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ecau.js`|`Ecau`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Eda3.js`|`Eda3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EhJb.js`|`EhJb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EhhY.js`|`EhhY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Eisa.js`|`Eisa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EldQ.js`|`EldQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EnOv.js`|`EnOv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EpBk.js`|`EpBk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Es0I.js`|`Es0I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Es3m.js`|`Es3m`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ExA7.js`|`ExA7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/EzpQ.js`|`EzpQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F+F2.js`|`F+F2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F/6a.js`|`F/6a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F0FE.js`|`F0FE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F1Ur.js`|`F1Ur`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F58p.js`|`F58p`|Đã đọc đoạn|[internal/desktop/screenshot_actions.go](internal/desktop/screenshot_actions.go), [internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/crop.go](internal/desktop/crop.go)|[client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go)|[2](docs/JS-EVIDENCE.md#media-136)|—|
|`study/main/compact-app/F6qJ.js`|`F6qJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F7QL.js`|`F7QL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F7zN.js`|`F7zN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/F8zz.js`|`F8zz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FAFm.js`|`FAFm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FAml.js`|`FAml`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FEqq.js`|`FEqq`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/events.go](internal/desktop/events.go) +6|—|[9](docs/JS-EVIDENCE.md#desktop-13)|—|
|`study/main/compact-app/FGiv.js`|`FGiv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FKO5.js`|`FKO5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FLJb.js`|`FLJb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FMKJ.js`|`FMKJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FPAf.js`|`FPAf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FPa7.js`|`FPa7`|Rỗng|—|—|—|—|
|`study/main/compact-app/FQ71.js`|`FQ71`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FQX0.js`|`FQX0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FQYi.js`|`FQYi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FR3V.js`|`FR3V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FVWG.js`|`FVWG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FZoo.js`|`FZoo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Fb3r.js`|`Fb3r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Fba/.js`|`Fba/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FdZK.js`|`FdZK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FhPC.js`|`FhPC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Fixj.js`|`Fixj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Fjri.js`|`Fjri`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Fnuy.js`|`Fnuy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FoAr.js`|`FoAr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/FvRu.js`|`FvRu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/G0Uy.js`|`G0Uy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/G2Qt.js`|`G2Qt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/G5d0.js`|`G5d0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/G8qQ.js`|`G8qQ`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/GAeq.js`|`GAeq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GDkl.js`|`GDkl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GDyq.js`|`GDyq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GHnx.js`|`GHnx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GNiM.js`|`GNiM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GR3I.js`|`GR3I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GRuw.js`|`GRuw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GSmh.js`|`GSmh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GYN9.js`|`GYN9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GfBU.js`|`GfBU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GggQ.js`|`GggQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GhXk.js`|`GhXk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GhaG.js`|`GhaG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Gk2f.js`|`Gk2f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GoyQ.js`|`GoyQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Gpy1.js`|`Gpy1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GqU.js`|`/GqU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Gtd2.js`|`Gtd2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GwC6.js`|`GwC6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/GwQQ.js`|`GwQQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H/Jn.js`|`H/Jn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H1m/.js`|`H1m/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H3Rp.js`|`H3Rp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H6wF.js`|`H6wF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H8ED.js`|`H8ED`|Chưa rà|—|—|—|—|
|`study/main/compact-app/H8j4.js`|`H8j4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HChc.js`|`HChc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HD3z.js`|`HD3z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HEcb.js`|`HEcb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HKRm.js`|`HKRm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HNyo.js`|`HNyo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HOxn.js`|`HOxn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HP3h.js`|`HP3h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HPcM.js`|`HPcM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HR1f.js`|`HR1f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HTMd.js`|`HTMd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HUeH.js`|`HUeH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HW/Q.js`|`HW/Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HWgd.js`|`HWgd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HYAF.js`|`HYAF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HYMz.js`|`HYMz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HcOx.js`|`HcOx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Hcke.js`|`Hcke`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Hfa6.js`|`Hfa6`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[4](docs/JS-EVIDENCE.md#desktop-20)|—|
|`study/main/compact-app/HkiG.js`|`HkiG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HnnB.js`|`HnnB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HsdT.js`|`HsdT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/HssT.js`|`HssT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Htpd.js`|`Htpd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Hvzi.js`|`Hvzi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I++M.js`|`I++M`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I+eb.js`|`I+eb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I/5K.js`|`I/5K`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I01J.js`|`I01J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I2ZF.js`|`I2ZF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I383.js`|`I383`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I6cF.js`|`I6cF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I78/.js`|`I78/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/I8vh.js`|`I8vh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IA/v.js`|`IA/v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IBX3.js`|`IBX3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IBtZ.js`|`IBtZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IKBN.js`|`IKBN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IKDA.js`|`IKDA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IPhx.js`|`IPhx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IUBu.js`|`IUBu`|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#sync-136)|—|
|`study/main/compact-app/IVHb.js`|`IVHb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ib8C.js`|`Ib8C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IcKz.js`|`IcKz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Id2.js`|`/Id2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IeyM.js`|`IeyM`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#desktop-24)|—|
|`study/main/compact-app/Ihnb.js`|`Ihnb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IlDj.js`|`IlDj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IpTV.js`|`IpTV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IpiK.js`|`IpiK`|Đã đọc đoạn|[internal/desktop/outbound_activity.go](internal/desktop/outbound_activity.go), [internal/inbox/checkpoint.go](internal/inbox/checkpoint.go)|—|[2](docs/JS-EVIDENCE.md#continuity-29)|—|
|`study/main/compact-app/IpzU.js`|`IpzU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IrwE.js`|`IrwE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/IuqM.js`|`IuqM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ivi+.js`|`Ivi+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/J4PK.js`|`J4PK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/J5BL.js`|`J5BL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/J5gn.js`|`J5gn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/J78i.js`|`J78i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/J7Az.js`|`J7Az`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JB9/.js`|`JB9/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JBy8.js`|`JBy8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JCF/.js`|`JCF/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JGI1.js`|`JGI1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JHgL.js`|`JHgL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JJ3Z.js`|`JJ3Z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JJ8X.js`|`JJ8X`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JLyq.js`|`JLyq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JOqG.js`|`JOqG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JRAD.js`|`JRAD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JRK.js`|`/JRK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JRkD.js`|`JRkD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JSQU.js`|`JSQU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JT5d.js`|`JT5d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JTzB.js`|`JTzB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JUCm.js`|`JUCm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JVAD.js`|`JVAD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JVSJ.js`|`JVSJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JVw.js`|`/JVw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JYJ5.js`|`JYJ5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jcck.js`|`Jcck`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jhe5.js`|`Jhe5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jlrq.js`|`Jlrq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jp4t.js`|`Jp4t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jtm0.js`|`Jtm0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ju6S.js`|`Ju6S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JvlW.js`|`JvlW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jvt4.js`|`Jvt4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/JwZZ.js`|`JwZZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Jz/+.js`|`Jz/+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K+9E.js`|`K+9E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K/Cq.js`|`K/Cq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K/tc.js`|`K/tc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K0Nb.js`|`K0Nb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K1kO.js`|`K1kO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K3mO.js`|`K3mO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K4+H.js`|`K4+H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K6wG.js`|`K6wG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K7Qs.js`|`K7Qs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K8Jz.js`|`K8Jz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/K8kB.js`|`K8kB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KA1r.js`|`KA1r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KBA3.js`|`KBA3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KBm5.js`|`KBm5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KEll.js`|`KEll`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KHTI.js`|`KHTI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KJ+J.js`|`KJ+J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KMkd.js`|`KMkd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KNWu.js`|`KNWu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KNc0.js`|`KNc0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KOcn.js`|`KOcn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KPWV.js`|`KPWV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KRcn.js`|`KRcn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KS+g.js`|`KS+g`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KSF8.js`|`KSF8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KTz0.js`|`KTz0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KavO.js`|`KavO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KfNM.js`|`KfNM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kh/u.js`|`Kh/u`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KjYM.js`|`KjYM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KmYQ.js`|`KmYQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kn1R.js`|`Kn1R`|Đã đọc đoạn|[internal/desktop/message_cards.go](internal/desktop/message_cards.go), [internal/desktop/photo_preview_cache.go](internal/desktop/photo_preview_cache.go)|—|[1](docs/JS-EVIDENCE.md#media-143)|—|
|`study/main/compact-app/KoSx.js`|`KoSx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kp8n.js`|`Kp8n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kqna.js`|`Kqna`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KsVl.js`|`KsVl`|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-135)|—|
|`study/main/compact-app/Ksa2.js`|`Ksa2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KvCr.js`|`KvCr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kwzu.js`|`Kwzu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/KxtQ.js`|`KxtQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Kz5y.js`|`Kz5y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/L7Lv.js`|`L7Lv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LFvy.js`|`LFvy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LHQ2.js`|`LHQ2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LHp5.js`|`LHp5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LLgs.js`|`LLgs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LLkn.js`|`LLkn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LQ/4.js`|`LQ/4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LRmi.js`|`LRmi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LSfJ.js`|`LSfJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LUv.js`|`/LUv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Lc6M.js`|`Lc6M`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Leln.js`|`Leln`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LhK0.js`|`LhK0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ljib.js`|`Ljib`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Loxo.js`|`Loxo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Lrq5.js`|`Lrq5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/LvDl.js`|`LvDl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M/L8.js`|`m/L8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M/ni.js`|`M/ni`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M0qH.js`|`M0qH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M2TY.js`|`M2TY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M55t.js`|`M55t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M6yh.js`|`M6yh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M7og.js`|`M7og`|Chưa rà|—|—|—|—|
|`study/main/compact-app/M9aL.js`|`M9aL`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/ME8x.js`|`ME8x`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MERt.js`|`MERt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MFBU.js`|`MFBU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MG4E.js`|`MG4E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MGWK.js`|`MGWK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MINH.js`|`MINH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MIYt.js`|`MIYt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ML2M.js`|`ML2M`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MLNk.js`|`MLNk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MMmD.js`|`MMmD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MPV0.js`|`MPV0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MSZs.js`|`MSZs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MWu7.js`|`MWu7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MXF5.js`|`MXF5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Maab.js`|`Maab`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MbQE.js`|`MbQE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MdMo.js`|`MdMo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Mgpg.js`|`Mgpg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MgzW.js`|`MgzW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Mi3D.js`|`Mi3D`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MlIO.js`|`MlIO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MmS8.js`|`MmS8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MrPd.js`|`MrPd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ms+D.js`|`Ms+D`|Chưa rà|—|—|—|—|
|`study/main/compact-app/MyaN.js`|`MyaN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Mz8P.js`|`Mz8P`|Chưa rà|—|—|—|—|
|`study/main/compact-app/N1xz.js`|`N1xz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/N3/w.js`|`N3/w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/N3bL.js`|`N3bL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NF1D.js`|`NF1D`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NFKh.js`|`NFKh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NFXW.js`|`NFXW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NFjz.js`|`NFjz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NKxu.js`|`NKxu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NLsH.js`|`NLsH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NOq7.js`|`NOq7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NOtv.js`|`NOtv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NPLm.js`|`NPLm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NPVW.js`|`NPVW`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[2](docs/JS-EVIDENCE.md#desktop-26)|—|
|`study/main/compact-app/NStS.js`|`NStS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NTiX.js`|`NTiX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NanH.js`|`NanH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NcB8.js`|`NcB8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Negr.js`|`Negr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ng9f.js`|`Ng9f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NgjO.js`|`NgjO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ngr4.js`|`Ngr4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NjZq.js`|`NjZq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Njqi.js`|`Njqi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Nk1h.js`|`Nk1h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NkYg.js`|`NkYg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Npjl.js`|`Npjl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ns3O.js`|`Ns3O`|Chưa rà|—|—|—|—|
|`study/main/compact-app/NykK.js`|`NykK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O+tg.js`|`O+tg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O0oS.js`|`O0oS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O0oV.js`|`O0oV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O2Of.js`|`O2Of`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O2re.js`|`O2re`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O7/Y.js`|`O7/Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/O7dg.js`|`O7dg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OBzi.js`|`OBzi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OCs9.js`|`OCs9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ODue.js`|`ODue`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OFAg.js`|`OFAg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OGfk.js`|`OGfk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OGgg.js`|`OGgg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OIYi.js`|`OIYi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OKQc.js`|`OKQc`|Rỗng|—|—|—|—|
|`study/main/compact-app/OLOl.js`|`OLOl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OLod.js`|`OLod`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OO8C.js`|`OO8C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OQP.js`|`/OQP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OTfX.js`|`OTfX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Oaa7.js`|`Oaa7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ob0Z.js`|`Ob0Z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ocsb.js`|`Ocsb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Of+w.js`|`Of+w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OfGl.js`|`OfGl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OfK0.js`|`OfK0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OjkT.js`|`OjkT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OlEr.js`|`OlEr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OmwH.js`|`OmwH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OnFH.js`|`OnFH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Onz0.js`|`Onz0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OoRJ.js`|`OoRJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/OreS.js`|`OreS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Oxv6.js`|`Oxv6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P+34.js`|`P+34`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P/J0.js`|`P/J0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P/rL.js`|`p/rL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P0bS.js`|`P0bS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P3lA.js`|`P3lA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P5OD.js`|`P5OD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/P7XM.js`|`P7XM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PA2r.js`|`PA2r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PB89.js`|`PB89`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PBHk.js`|`PBHk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PDOQ.js`|`PDOQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PDX0.js`|`PDX0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PENp.js`|`PENp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PFyZ.js`|`PFyZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PGkK.js`|`PGkK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PGvV.js`|`PGvV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PJMN.js`|`PJMN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PJlo.js`|`PJlo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PJuT.js`|`PJuT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PLj1.js`|`PLj1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PObO.js`|`PObO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PQ6H.js`|`PQ6H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PQA1.js`|`PQA1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PQr4.js`|`PQr4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PR6I.js`|`PR6I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PVpz.js`|`PVpz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PXiR.js`|`PXiR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PaKp.js`|`PaKp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PdSl.js`|`PdSl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Pe6h.js`|`Pe6h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PeUW.js`|`PeUW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PhBv.js`|`PhBv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PmM3.js`|`PmM3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PmZf.js`|`PmZf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PpIw.js`|`PpIw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Puk3.js`|`Puk3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/PvD+.js`|`PvD+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q+44.js`|`Q+44`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q+z3.js`|`Q+z3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q3fx.js`|`Q3fx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q6LI.js`|`Q6LI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q7+W.js`|`Q7+W`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Q9w+.js`|`Q9w+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QB2e.js`|`QB2e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QILm.js`|`QILm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QIkJ.js`|`QIkJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QS11.js`|`QS11`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QWwp.js`|`QWwp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QX98.js`|`QX98`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QY2W.js`|`QY2W`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QduZ.js`|`QduZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qj4J.js`|`Qj4J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QkVE.js`|`QkVE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qo9l.js`|`Qo9l`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qpln.js`|`Qpln`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QqLw.js`|`QqLw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qs2e.js`|`Qs2e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qs3B.js`|`Qs3B`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qs9i.js`|`Qs9i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qswa.js`|`Qswa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qu/n.js`|`Qu/n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QuJL.js`|`QuJL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/QxEN.js`|`QxEN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Qzzd.js`|`Qzzd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/R2CK.js`|`R2CK`|Trùng đoạn|Trùng [internal/desktop/archive.go](internal/desktop/archive.go), [internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go)|—|[2](docs/JS-EVIDENCE.md#sync-132)|—|
|`study/main/compact-app/RAbO.js`|`RAbO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RAwQ.js`|`RAwQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RF7s.js`|`RF7s`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RHep.js`|`RHep`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RI6O.js`|`RI6O`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RK3t.js`|`RK3t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RN61.js`|`RN61`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ROyO.js`|`ROyO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RSjF.js`|`RSjF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RSpE.js`|`RSpE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RUFQ.js`|`RUFQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RYgg.js`|`RYgg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RZWB.js`|`RZWB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RfpG.js`|`RfpG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Rlqv.js`|`Rlqv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RnBS.js`|`RnBS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RnhZ.js`|`RnhZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RoFp.js`|`RoFp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Rw5y.js`|`Rw5y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/RxAc.js`|`RxAc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ryh/.js`|`Ryh/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Rz5A.js`|`Rz5A`|Chưa rà|—|—|—|—|
|`study/main/compact-app/S5Wl.js`|`S5Wl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/S6kV.js`|`S6kV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/S6ln.js`|`S6ln`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SCdA.js`|`SCdA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SDw0.js`|`SDw0`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/SFxW.js`|`SFxW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SGjP.js`|`SGjP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SIxC.js`|`SIxC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SLRW.js`|`SLRW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SMVp.js`|`SMVp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SX61.js`|`SX61`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SYHD.js`|`SYHD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SatO.js`|`SatO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SfDO.js`|`SfDO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SfRM.js`|`SfRM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/SnjC.js`|`SnjC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Stgp.js`|`Stgp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/T0aS.js`|`T0aS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/T6G6.js`|`T6G6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/T7kW.js`|`T7kW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TCI8.js`|`TCI8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TCJ/.js`|`TCJ/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TF3C.js`|`TF3C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/THES.js`|`THES`|Chưa rà|—|—|—|—|
|`study/main/compact-app/THEV.js`|`THEV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TMBm.js`|`TMBm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TMLr.js`|`TMLr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TMOa.js`|`TMOa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TMdL.js`|`TMdL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TNMF.js`|`TNMF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TWQb.js`|`TWQb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TdXX.js`|`TdXX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ThTW.js`|`ThTW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TlYt.js`|`TlYt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/To31.js`|`To31`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Tp0g.js`|`Tp0g`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Tr6L.js`|`Tr6L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TuBq.js`|`TuBq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TulE.js`|`TulE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TvSv.js`|`TvSv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/TxYb.js`|`TxYb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/U/wY.js`|`U/wY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/U6jy.js`|`U6jy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/U8FG.js`|`U8FG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/U9cI.js`|`U9cI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UCR5.js`|`UCR5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UDhR.js`|`UDhR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UEfB.js`|`UEfB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UIXT.js`|`UIXT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UJDs.js`|`UJDs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UK+n.js`|`UK+n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UK4g.js`|`UK4g`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UMSQ.js`|`UMSQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UN8J.js`|`UN8J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UNVE.js`|`UNVE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UO+e.js`|`UO+e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UQ3f.js`|`UQ3f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/USCx.js`|`USCx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UTVS.js`|`UTVS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UURK.js`|`UURK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UXua.js`|`UXua`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Uc0j.js`|`Uc0j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Uelk.js`|`Uelk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UfRf.js`|`UfRf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ugvu.js`|`Ugvu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Uhae.js`|`Uhae`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UiaE.js`|`UiaE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ujx3.js`|`Ujx3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UnF2.js`|`UnF2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UpQW.js`|`UpQW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ur1D.js`|`Ur1D`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Us5w.js`|`Us5w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/UthW.js`|`UthW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Uv7S.js`|`Uv7S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Uzj0.js`|`Uzj0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V/9d.js`|`V/9d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V/gh.js`|`V/gh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V/rv.js`|`v/rv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V1e.js`|`/V1e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V2x9.js`|`V2x9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V46n.js`|`V46n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V6Ve.js`|`V6Ve`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V8xY.js`|`V8xY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/V9sK.js`|`V9sK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VJTW.js`|`VJTW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VQZP.js`|`VQZP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VSNY.js`|`VSNY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VSQm.js`|`VSQm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VShk.js`|`VShk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VTBJ.js`|`VTBJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VVt6.js`|`VVt6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VWnJ.js`|`VWnJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VYFn.js`|`VYFn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VZhY.js`|`VZhY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VZvq.js`|`VZvq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vclq.js`|`Vclq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vmt4.js`|`Vmt4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VmuJ.js`|`VmuJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VpIT.js`|`VpIT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VsLK.js`|`VsLK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vsvh.js`|`Vsvh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VtPO.js`|`VtPO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vu81.js`|`Vu81`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VvWY.js`|`VvWY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/VxEN.js`|`VxEN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vxli.js`|`Vxli`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vy5r.js`|`Vy5r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Vywy.js`|`Vywy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/W+DE.js`|`W+DE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/W3fk.js`|`W3fk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/W3re.js`|`W3re`|Chưa rà|—|—|—|—|
|`study/main/compact-app/W8fB.js`|`W8fB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WD9W.js`|`WD9W`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WDgi.js`|`WDgi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WFT1.js`|`WFT1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WFqU.js`|`WFqU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WGcu.js`|`WGcu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WHLT.js`|`WHLT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WHjd.js`|`WHjd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WKFt.js`|`WKFt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WPNs.js`|`WPNs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WQ9x.js`|`WQ9x`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WSI5.js`|`WSI5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WUfm.js`|`WUfm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WUlk.js`|`WUlk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WV3.js`|`/WV3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WVan.js`|`WVan`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WYAk.js`|`WYAk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WYrj.js`|`WYrj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wc52.js`|`Wc52`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WetM.js`|`WetM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wf4.js`|`/Wf4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WiCt.js`|`WiCt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wjhb.js`|`Wjhb`|Rỗng|—|—|—|—|
|`study/main/compact-app/WkXI.js`|`WkXI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WlON.js`|`WlON`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WlaI.js`|`WlaI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wn1/.js`|`Wn1/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wnn1.js`|`Wnn1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WosZ.js`|`WosZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wsuc.js`|`Wsuc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wv91.js`|`Wv91`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WvpN.js`|`WvpN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WxRl.js`|`WxRl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/WyCu.js`|`WyCu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Wypo.js`|`Wypo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/X31w.js`|`X31w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/X34b.js`|`X34b`|Chưa rà|—|—|—|—|
|`study/main/compact-app/X5v.js`|`/X5v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/X709.js`|`X709`|Chưa rà|—|—|—|—|
|`study/main/compact-app/X7dR.js`|`X7dR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XB6V.js`|`XB6V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XD9Q.js`|`XD9Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XDOQ.js`|`XDOQ`|Đã đọc đoạn|[internal/desktop/events.go](internal/desktop/events.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[1](docs/JS-EVIDENCE.md#desktop-31)|—|
|`study/main/compact-app/XDpg.js`|`XDpg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XDu3.js`|`XDu3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XG9t.js`|`XG9t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XGwC.js`|`XGwC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XJ/a.js`|`XJ/a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XKXC.js`|`XKXC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XLvN.js`|`XLvN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XMvv.js`|`XMvv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XP29.js`|`XP29`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XPAe.js`|`XPAe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XQrA.js`|`XQrA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XSSL.js`|`XSSL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XUC.js`|`/XUC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XVBg.js`|`XVBg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XaGS.js`|`XaGS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XdWb.js`|`XdWb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Xhqo.js`|`Xhqo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Xi7e.js`|`Xi7e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Xk0L.js`|`Xk0L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Xkum.js`|`Xkum`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XnP8.js`|`XnP8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XuBa.js`|`XuBa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/XvhB.js`|`XvhB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y+1P.js`|`Y+1P`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y2Yi.js`|`Y2Yi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y2h9.js`|`Y2h9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y41u.js`|`Y41u`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y58e.js`|`Y58e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Y6nd.js`|`Y6nd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YBdB.js`|`YBdB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YESw.js`|`YESw`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/YEoC.js`|`YEoC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YL8B.js`|`YL8B`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YLEV.js`|`YLEV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YNIk.js`|`YNIk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YRex.js`|`YRex`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YSYp.js`|`YSYp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YTAV.js`|`YTAV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YZMJ.js`|`YZMJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YZti.js`|`YZti`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YeLo.js`|`YeLo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YhJ2.js`|`YhJ2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YinS.js`|`YinS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Yl80.js`|`Yl80`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Ym2y.js`|`Ym2y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YqD2.js`|`YqD2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YrRS.js`|`YrRS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/YuTi.js`|`YuTi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z+6F.js`|`Z+6F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z0GY.js`|`Z0GY`|Rỗng|—|—|—|—|
|`study/main/compact-app/Z0cm.js`|`Z0cm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z1yI.js`|`Z1yI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z3Ei.js`|`Z3Ei`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z4QM.js`|`Z4QM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z7YX.js`|`Z7YX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z8gs.js`|`Z8gs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z8oC.js`|`Z8oC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Z9lY.js`|`Z9lY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZAMP.js`|`ZAMP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZBh2.js`|`ZBh2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZC5O.js`|`ZC5O`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZFWI.js`|`ZFWI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZG3m.js`|`ZG3m`|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#sync-137)|—|
|`study/main/compact-app/ZJO7.js`|`ZJO7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZLCw.js`|`ZLCw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZQXI.js`|`ZQXI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZQzv.js`|`ZQzv`|Đã đọc đoạn|[internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go), [internal/desktop/desktop.go](internal/desktop/desktop.go)|—|[2](docs/JS-EVIDENCE.md#desktop-32)|—|
|`study/main/compact-app/ZR4k.js`|`ZR4k`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZS7o.js`|`ZS7o`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZTxy.js`|`ZTxy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZUCT.js`|`ZUCT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZWtO.js`|`ZWtO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZZFE.js`|`ZZFE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Zd59.js`|`Zd59`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Zduo.js`|`Zduo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZkNC.js`|`ZkNC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZlRU.js`|`ZlRU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Zm6R.js`|`Zm6R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZmdH.js`|`ZmdH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ZpdI.js`|`ZpdI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/Zwl0.js`|`Zwl0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/a7gF.js`|`a7gF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/a8aq.js`|`a8aq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/a9ph.js`|`a9ph`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aBYf.js`|`aBYf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aDNc.js`|`aDNc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aGTM.js`|`aGTM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aGTv.js`|`aGTv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aIdf.js`|`aIdf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aIsn.js`|`aIsn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aLZP.js`|`aLZP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aMN+.js`|`aMN+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aNJV.js`|`aNJV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aNko.js`|`aNko`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aOH.js`|`/aOH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aQkU.js`|`aQkU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aTK+.js`|`aTK+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aUQ.js`|`/aUQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aUsF.js`|`aUsF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aYk2.js`|`aYk2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/aZpx.js`|`aZpx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/abIc.js`|`abIc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ac9z.js`|`ac9z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/adU4.js`|`adU4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ae89.js`|`ae89`|Chưa rà|—|—|—|—|
|`study/main/compact-app/afO8.js`|`afO8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ahcC.js`|`ahcC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ai/C.js`|`ai/C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ajHx.js`|`ajHx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/al0A.js`|`al0A`|Rỗng|—|—|—|—|
|`study/main/compact-app/amaH.js`|`amaH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/asXX.js`|`asXX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ascj.js`|`ascj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/at4Q.js`|`at4Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/az/N.js`|`az/N`|Chưa rà|—|—|—|—|
|`study/main/compact-app/b12v.js`|`b12v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/b1Dy.js`|`b1Dy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/b1it.js`|`b1it`|Chưa rà|—|—|—|—|
|`study/main/compact-app/b3Jv.js`|`b3Jv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/b6zn.js`|`b6zn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bAum.js`|`bAum`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bBLl.js`|`bBLl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bCTL.js`|`bCTL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bF6G.js`|`bF6G`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bIM+.js`|`bIM+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bOMt.js`|`bOMt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bQZW.js`|`bQZW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bQjk.js`|`bQjk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bSL8.js`|`bSL8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bVe7.js`|`bVe7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bWsk.js`|`bWsk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bXEZ.js`|`bXEZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bXNB.js`|`bXNB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bXm7.js`|`bXm7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bXrz.js`|`bXrz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bYM6.js`|`bYM6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bbdC.js`|`bbdC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bfOK.js`|`bfOK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bfvK.js`|`bfvK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bhjE.js`|`bhjE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/birp.js`|`birp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bl3E.js`|`bl3E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bpih.js`|`bpih`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bpjh.js`|`bpjh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bqdI.js`|`bqdI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bqz/.js`|`bqz/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/brIC.js`|`brIC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/busE.js`|`busE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bvZ.js`|`/bvZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bvuK.js`|`bvuK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bxKX.js`|`bxKX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bxd5.js`|`bxd5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/bzos.js`|`bzos`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c0KM.js`|`c0KM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c1Zp.js`|`c1Zp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c21q.js`|`c21q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c6wG.js`|`c6wG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c7YD.js`|`c7YD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/c9UV.js`|`c9UV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cFgT.js`|`cFgT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cIbA.js`|`cIbA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cIyb.js`|`cIyb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cLPV.js`|`cLPV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cLpG.js`|`cLpG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cMGj.js`|`cMGj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cO5H.js`|`cO5H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cOPa.js`|`cOPa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cPNl.js`|`cPNl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cRix.js`|`cRix`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cTwy.js`|`cTwy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cUNJ.js`|`cUNJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cUo3.js`|`cUo3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cWDS.js`|`cWDS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cZjg.js`|`cZjg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cZzy.js`|`cZzy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cckQ.js`|`cckQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cdVy.js`|`cdVy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ce7i.js`|`ce7i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cfAG.js`|`cfAG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cibw.js`|`cibw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cj3i.js`|`cj3i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ckZf.js`|`ckZf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cnBV.js`|`cnBV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cnL9.js`|`cnL9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cuXR.js`|`cuXR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cuh1.js`|`cuh1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/cv67.js`|`cv67`|Chưa rà|—|—|—|—|
|`study/main/compact-app/czMo.js`|`czMo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/d04y.js`|`d04y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/d22t.js`|`d22t`|Chưa rà|—|—|—|—|
|`study/main/compact-app/d4+c.js`|`d4+c`|Chưa rà|—|—|—|—|
|`study/main/compact-app/d4tf.js`|`d4tf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/d74q.js`|`d74q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dBg+.js`|`dBg+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dD9F.js`|`dD9F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dFSO.js`|`dFSO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dNwA.js`|`dNwA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dOGX.js`|`dOGX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dPec.js`|`dPec`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dPvw.js`|`dPvw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dWNG.js`|`dWNG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/db6u.js`|`db6u`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ddfm.js`|`ddfm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/deobfuscated.js`|—|Chưa rà|—|—|—|—|
|`study/main/compact-app/dg0a.js`|`dg0a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/diOI.js`|`diOI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/djrM.js`|`djrM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dkYk.js`|`dkYk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dlPl.js`|`dlPl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dnEP.js`|`dnEP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dsbF.js`|`dsbF`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/dt0z.js`|`dt0z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dtjM.js`|`dtjM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/dw+o.js`|`dw+o`|Chưa rà|—|—|—|—|
|`study/main/compact-app/e+ae.js`|`e+ae`|Chưa rà|—|—|—|—|
|`study/main/compact-app/e4Nc.js`|`e4Nc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/e7zE.js`|`e7zE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eA/Y.js`|`eA/Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eBEg.js`|`eBEg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eBen.js`|`eBen`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eCJT.js`|`eCJT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eDl+.js`|`eDl+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eLHk.js`|`eLHk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eLrU.js`|`eLrU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ePA9.js`|`ePA9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eQum.js`|`eQum`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eUgh.js`|`eUgh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eVKs.js`|`eVKs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eVLP.js`|`eVLP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eXoQ.js`|`eXoQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eZIG.js`|`eZIG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eaBs.js`|`eaBs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ebA4.js`|`ebA4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ebwN.js`|`ebwN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/egyx.js`|`egyx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ekgI.js`|`ekgI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/er0w.js`|`er0w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/eroO.js`|`eroO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ewG4.js`|`ewG4`|Rỗng|—|—|—|—|
|`study/main/compact-app/ex88.js`|`ex88`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ez9R.js`|`ez9R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ezdo.js`|`ezdo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f+DB.js`|`f+DB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f1TF.js`|`f1TF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f2MM.js`|`f2MM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f2iV.js`|`f2iV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f3hS.js`|`f3hS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f3lG.js`|`f3lG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f4Op.js`|`f4Op`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f5p1.js`|`f5p1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f8od.js`|`f8od`|Chưa rà|—|—|—|—|
|`study/main/compact-app/f9ZI.js`|`f9ZI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fDnD.js`|`fDnD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fEax.js`|`fEax`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fFCC.js`|`fFCC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fGT3.js`|`fGT3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fKzl.js`|`fKzl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fMdM.js`|`fMdM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fPcq.js`|`fPcq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fPfv.js`|`fPfv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fR8H.js`|`fR8H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fUQU.js`|`fUQU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fXKp.js`|`fXKp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fYZ/.js`|`fYZ/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fZFp.js`|`fZFp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fbaH.js`|`fbaH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fbdB.js`|`fbdB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fc/q.js`|`fc/q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ffs0.js`|`ffs0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fhe8.js`|`fhe8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fipc.js`|`fipc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fkoK.js`|`fkoK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fmPE.js`|`fmPE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fo04.js`|`fo04`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fsN4.js`|`fsN4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fsQs.js`|`fsQs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/fzPg.js`|`fzPg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g+8e.js`|`g+8e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g+yy.js`|`g+yy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g2K1.js`|`g2K1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g4iU.js`|`g4iU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g55F.js`|`g55F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g6v/.js`|`g6v/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/g74s.js`|`g74s`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gLCW.js`|`gLCW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gLGQ.js`|`gLGQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gLa4.js`|`gLa4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gLwZ.js`|`gLwZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gPyz.js`|`gPyz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gR4b.js`|`gR4b`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gSyM.js`|`gSyM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gVVK.js`|`gVVK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gXnL.js`|`gXnL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gYso.js`|`gYso`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gZ/1.js`|`gZ/1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gb/T.js`|`gb/T`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gekB.js`|`gekB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gjCT.js`|`gjCT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/glkn.js`|`glkn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/glrk.js`|`glrk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gmWB.js`|`gmWB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gn3U.js`|`gn3U`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gpS1.js`|`gpS1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gq9c.js`|`gq9c`|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#sync-128)|—|
|`study/main/compact-app/gsBV.js`|`gsBV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gyOB.js`|`gyOB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/gzrF.js`|`gzrF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/h+6H.js`|`h+6H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/h0FH.js`|`h0FH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/h0S/.js`|`h0S/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/h5jD.js`|`h5jD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/h7ts.js`|`h7ts`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hAuD.js`|`hAuD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hCQT.js`|`hCQT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hHSr.js`|`hHSr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hKrs.js`|`hKrs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hNz9.js`|`hNz9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hOFJ.js`|`hOFJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hQeU.js`|`hQeU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hQkV.js`|`hQkV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hU+V.js`|`hU+V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hZSv.js`|`hZSv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hZq2.js`|`hZq2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hd4z.js`|`hd4z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hgxZ.js`|`hgxZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hh1v.js`|`hh1v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hj6s.js`|`hj6s`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hkEV.js`|`hkEV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hnKe.js`|`hnKe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/honF.js`|`honF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hsid.js`|`hsid`|Chưa rà|—|—|—|—|
|`study/main/compact-app/htfN.js`|`htfN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hwZC.js`|`hwZC`|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-44)|—|
|`study/main/compact-app/hwdV.js`|`hwdV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hwpZ.js`|`hwpZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hxO.js`|`/hxO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hyoZ.js`|`hyoZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hypo.js`|`hypo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/hzFW.js`|`hzFW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/i3ZC.js`|`i3ZC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/i3eE.js`|`i3eE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/i6mH.js`|`i6mH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/i9Wf.js`|`i9Wf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iD3V.js`|`iD3V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iEDd.js`|`iEDd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iFDN.js`|`iFDN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iFxG.js`|`iFxG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iGh7.js`|`iGh7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iIBh.js`|`iIBh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iOlg.js`|`iOlg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iSVu.js`|`iSVu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iVi/.js`|`iVi/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iYuL.js`|`iYuL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ibJV.js`|`ibJV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ibl3.js`|`ibl3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/icBU.js`|`icBU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/if72.js`|`if72`|Chưa rà|—|—|—|—|
|`study/main/compact-app/igA5.js`|`igA5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/igLU.js`|`igLU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/igW/.js`|`igW/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ijAY.js`|`ijAY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/inJM.js`|`inJM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/index.js`|`1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iqBP.js`|`iqBP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iqFI.js`|`iqFI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iqN/.js`|`iqN/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/irOh.js`|`irOh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/irp2.js`|`irp2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/isqf.js`|`isqf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/itLX.js`|`itLX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/itVW.js`|`itVW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/iwXt.js`|`iwXt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/j3xw.js`|`j3xw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/j6F3.js`|`j6F3`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/tray_windows.go](internal/desktop/tray_windows.go), [internal/desktop/events.go](internal/desktop/events.go)|—|[2](docs/JS-EVIDENCE.md#desktop-25)|—|
|`study/main/compact-app/j6JD.js`|`j6JD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/j6Qk.js`|`j6Qk`|Đã đọc đoạn|[internal/desktop/crop.go](internal/desktop/crop.go), [internal/desktop/crop_capture_windows.go](internal/desktop/crop_capture_windows.go)|—|[1](docs/JS-EVIDENCE.md#media-133)|—|
|`study/main/compact-app/j6TC.js`|`j6TC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/j9QD.js`|`j9QD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jADw.js`|`jADw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jBmD.js`|`jBmD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jDHv.js`|`jDHv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jENR.js`|`jENR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jF8c.js`|`jF8c`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jGDt.js`|`jGDt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jGO8.js`|`jGO8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jK02.js`|`jK02`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jKBE.js`|`jKBE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jKqA.js`|`jKqA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jMEt.js`|`jMEt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jMmK.js`|`jMmK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jO2K.js`|`jO2K`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/jO9C.js`|`jO9C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jR/Q.js`|`jR/Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jUeY.js`|`jUeY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jVS+.js`|`jVS+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jVWQ.js`|`jVWQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jVdC.js`|`jVdC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jWEn.js`|`jWEn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jWj9.js`|`jWj9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jX2W.js`|`jX2W`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ja2.js`|`/ja2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jfSC.js`|`jfSC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jgF9.js`|`jgF9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jgdE.js`|`jgdE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jlTf.js`|`jlTf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jle/.js`|`jle/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jnO4.js`|`jnO4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/joXu.js`|`joXu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/juUo.js`|`juUo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/jx5j.js`|`jx5j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/k+1r.js`|`k+1r`|Chưa rà|—|—|—|—|
|`study/main/compact-app/k318.js`|`k318`|Chưa rà|—|—|—|—|
|`study/main/compact-app/k4W9.js`|`k4W9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/k4gg.js`|`k4gg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/k7jf.js`|`k7jf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kCR7.js`|`kCR7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kEOa.js`|`kEOa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kFM4.js`|`kFM4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kMf4.js`|`kMf4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kMlu.js`|`kMlu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kOOl.js`|`kOOl`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kOpN.js`|`kOpN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kPHX.js`|`kPHX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kR0C.js`|`kR0C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kRJp.js`|`kRJp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kRrI.js`|`kRrI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kUq7.js`|`kUq7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kYBA.js`|`kYBA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kabX.js`|`kabX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kbA8.js`|`kbA8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kekF.js`|`kekF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kiQV.js`|`kiQV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/km3+.js`|`km3+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kn3K.js`|`kn3K`|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#continuity-28)|—|
|`study/main/compact-app/kpp9.js`|`kpp9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ksIU.js`|`ksIU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/kzk9.js`|`kzk9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/l49+.js`|`l49+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/l5ep.js`|`l5ep`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lJG1.js`|`lJG1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lL4J.js`|`lL4J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lLtp.js`|`lLtp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lMq5.js`|`lMq5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lPSh.js`|`lPSh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lPiR.js`|`lPiR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lQ9Q.js`|`lQ9Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lQuR.js`|`lQuR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lSCD.js`|`lSCD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lSNA.js`|`lSNA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lUm7.js`|`lUm7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lXYu.js`|`lXYu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lXb1.js`|`lXb1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lXzo.js`|`lXzo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lYtQ.js`|`lYtQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lc+2.js`|`lc+2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lgnt.js`|`lgnt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ljhN.js`|`ljhN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ljxA.js`|`ljxA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lkcE.js`|`lkcE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lm0R.js`|`lm0R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lnAm.js`|`lnAm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lnE3.js`|`lnE3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/loYQ.js`|`loYQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lrmY.js`|`lrmY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lrpe.js`|`lrpe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lsb7.js`|`lsb7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ltny.js`|`ltny`|Chưa rà|—|—|—|—|
|`study/main/compact-app/lyxo.js`|`lyxo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m22.js`|`/m22`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m5+h.js`|`m5+h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m5k+.js`|`m5k+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m6FW.js`|`m6FW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m7LJ.js`|`m7LJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/m9PU.js`|`m9PU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mBxU.js`|`mBxU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mF9A.js`|`mF9A`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mH/u.js`|`mH/u`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mHny.js`|`mHny`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mNvP.js`|`mNvP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mUMT.js`|`mUMT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mWoq.js`|`mWoq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mXDK.js`|`mXDK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mZzu.js`|`mZzu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mdPL.js`|`mdPL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mdsp.js`|`mdsp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mf6J.js`|`mf6J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mfzr.js`|`mfzr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mmos.js`|`mmos`|Chưa rà|—|—|—|—|
|`study/main/compact-app/moCT.js`|`moCT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/molo.js`|`molo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mpOJ.js`|`mpOJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mqPU.js`|`mqPU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mrdr.js`|`mrdr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/msIP.js`|`msIP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mw/K.js`|`mw/K`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mwFN.js`|`mwFN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mwIZ.js`|`mwIZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mx6n.js`|`mx6n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/myIm.js`|`myIm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/mzek.js`|`mzek`|Chưa rà|—|—|—|—|
|`study/main/compact-app/n3va.js`|`n3va`|Chưa rà|—|—|—|—|
|`study/main/compact-app/n5c.js`|`/n5c`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nAZb.js`|`nAZb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nDv2.js`|`nDv2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nICQ.js`|`nICQ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nL6q.js`|`nL6q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nL81.js`|`nL81`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nMW2.js`|`nMW2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nMWc.js`|`nMWc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nQyA.js`|`nQyA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nR7o.js`|`nR7o`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nTkf.js`|`nTkf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nY/Y.js`|`nY/Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nb/l.js`|`nb/l`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ndDP.js`|`ndDP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ngh0.js`|`ngh0`|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-11)|—|
|`study/main/compact-app/nhJq.js`|`nhJq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nhcp.js`|`nhcp`|Rỗng|—|—|—|—|
|`study/main/compact-app/nmnc.js`|`nmnc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nnli.js`|`nnli`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ntjm.js`|`ntjm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ntrT.js`|`ntrT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nu/b.js`|`nu/b`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nu5z.js`|`nu5z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/nyYc.js`|`nyYc`|Chưa rà|—|—|—|—|
|`study/main/compact-app/o+6O.js`|`o+6O`|Chưa rà|—|—|—|—|
|`study/main/compact-app/o1bE.js`|`o1bE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/o7f7.js`|`o7f7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oEZn.js`|`oEZn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oKM5.js`|`oKM5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oPEB.js`|`oPEB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oPU.js`|`/oPU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oPp/.js`|`oPp/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oRsZ.js`|`oRsZ`|Đã đọc đoạn|[internal/desktop/stickers.go](internal/desktop/stickers.go)|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[2](docs/JS-EVIDENCE.md#media-141)|—|
|`study/main/compact-app/oRuE.js`|`oRuE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oS2z.js`|`oS2z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oXif.js`|`oXif`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oaIa.js`|`oaIa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ob6U.js`|`ob6U`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ohE5.js`|`ohE5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ojpJ.js`|`ojpJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/okAK.js`|`okAK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/onxW.js`|`onxW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ooQL.js`|`ooQL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ot/0.js`|`ot/0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ou5d.js`|`ou5d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/owjw.js`|`owjw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oxjq.js`|`oxjq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oyvS.js`|`oyvS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/oz23.js`|`oz23`|Chưa rà|—|—|—|—|
|`study/main/compact-app/p4FW.js`|`p4FW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pA7S.js`|`pA7S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pAZ0.js`|`pAZ0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pF/J.js`|`pF/J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pFPG.js`|`pFPG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pFuz.js`|`pFuz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pGKS.js`|`pGKS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pLyX.js`|`pLyX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pM5F.js`|`pM5F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pMzR.js`|`pMzR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pP8i.js`|`pP8i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pRPw.js`|`pRPw`|Đã đọc đoạn|—|—|[2](docs/JS-EVIDENCE.md#desktop-29)|—|
|`study/main/compact-app/pRxM.js`|`pRxM`|Đã đọc đoạn|[internal/desktop/reaction_activity.go](internal/desktop/reaction_activity.go)|—|[1](docs/JS-EVIDENCE.md#continuity-31)|—|
|`study/main/compact-app/pS/f.js`|`pS/f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pS9Y.js`|`pS9Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pSRY.js`|`pSRY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pTKM.js`|`pTKM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pUn9.js`|`pUn9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pVYv.js`|`pVYv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pXAF.js`|`pXAF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pY1j.js`|`pY1j`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/pYq5.js`|`pYq5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pa5I.js`|`pa5I`|Chưa rà|—|—|—|—|
|`study/main/compact-app/peYA.js`|`peYA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pi5w.js`|`pi5w`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pjif.js`|`pjif`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pkW7.js`|`pkW7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pltu.js`|`pltu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pnQV.js`|`pnQV`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#desktop-28)|—|
|`study/main/compact-app/poPE.js`|`poPE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ppGB.js`|`ppGB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/pzZA.js`|`pzZA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/q1Jy.js`|`q1Jy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/q1xB.js`|`q1xB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/q94S.js`|`q94S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qAY7.js`|`qAY7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qBft.js`|`qBft`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qCzP.js`|`qCzP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qEvd.js`|`qEvd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qFsm.js`|`qFsm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qGip.js`|`qGip`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qJsZ.js`|`qJsZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qKSY.js`|`qKSY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qM6L.js`|`qM6L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qOX6.js`|`qOX6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qPak.js`|`qPak`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qSUv.js`|`qSUv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qUfe.js`|`qUfe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qeoA.js`|`qeoA`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qkOD.js`|`qkOD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qkcG.js`|`qkcG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qn17.js`|`qn17`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qoGn.js`|`qoGn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qpwH.js`|`qpwH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qrue.js`|`qrue`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qt7G.js`|`qt7G`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qu8F.js`|`qu8F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qvJo.js`|`qvJo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/qyuN.js`|`qyuN`|Chưa rà|—|—|—|—|
|`study/main/compact-app/r+D/.js`|`r+D/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/r1uz.js`|`r1uz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/r4qL.js`|`r4qL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rB4H.js`|`rB4H`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rCOr.js`|`rCOr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rCQs.js`|`rCQs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rIrU.js`|`rIrU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rJzB.js`|`rJzB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rKPM.js`|`rKPM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rKVr.js`|`rKVr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rPnE.js`|`rPnE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rSST.js`|`rSST`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rWMq.js`|`rWMq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rXFu.js`|`rXFu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rY0A.js`|`rY0A`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rY3L.js`|`rY3L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/raLr.js`|`raLr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rbXx.js`|`rbXx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rdC+.js`|`rdC+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rfnr.js`|`rfnr`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rfoB.js`|`rfoB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rgDh.js`|`rgDh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rkiK.js`|`rkiK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rlKW.js`|`rlKW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/roQ+.js`|`roQ+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rors.js`|`rors`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rp9B.js`|`rp9B`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rpyf.js`|`rpyf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rttU.js`|`rttU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rw62.js`|`rw62`|Chưa rà|—|—|—|—|
|`study/main/compact-app/rznp.js`|`rznp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/s+ix.js`|`s+ix`|Chưa rà|—|—|—|—|
|`study/main/compact-app/s+uk.js`|`s+uk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/s4SY.js`|`s4SY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/s8mH.js`|`s8mH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sCty.js`|`sCty`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sEf8.js`|`sEf8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sF7.js`|`/sF7`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#desktop-30)|—|
|`study/main/compact-app/sJ5P.js`|`sJ5P`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sJ85.js`|`sJ85`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sKSJ.js`|`sKSJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sQiz.js`|`sQiz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sRf1.js`|`sRf1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sSGM.js`|`sSGM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sWr8.js`|`sWr8`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sX+.js`|`/sX+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sZU/.js`|`sZU/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sZro.js`|`sZro`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sagk.js`|`sagk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sd9y.js`|`sd9y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sgUo.js`|`sgUo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sgbg.js`|`sgbg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sgrp.js`|`sgrp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/shjB.js`|`shjB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/shrj.js`|`shrj`|Chưa rà|—|—|—|—|
|`study/main/compact-app/smYq.js`|`smYq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sp3z.js`|`sp3z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/spQ0.js`|`spQ0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/spuD.js`|`spuD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ssGk.js`|`ssGk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/stHK.js`|`stHK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/suu3.js`|`suu3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/sv2S.js`|`sv2S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/swpq.js`|`swpq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/t+mt.js`|`t+mt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tB16.js`|`tB16`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tG6E.js`|`tG6E`|Trùng đoạn|Trùng [internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#media-134)|—|
|`study/main/compact-app/tGlX.js`|`tGlX`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tMB7.js`|`tMB7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tN50.js`|`tN50`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tOZL.js`|`tOZL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tPF4.js`|`tPF4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tQB5.js`|`tQB5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tT3J.js`|`tT3J`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tUCv.js`|`tUCv`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tW87.js`|`tW87`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tadb.js`|`tadb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tbfe.js`|`tbfe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tdV2.js`|`tdV2`|Trùng đoạn|Trùng [internal/desktop/message_cards.go](internal/desktop/message_cards.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go), [internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[2](docs/JS-EVIDENCE.md#media-18)|—|
|`study/main/compact-app/teaq.js`|`teaq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/thbk.js`|`thbk`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tiKJ.js`|`tiKJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tjgS.js`|`tjgS`|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#continuity-32)|—|
|`study/main/compact-app/tkqm.js`|`tkqm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tlh6.js`|`tlh6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tri7.js`|`tri7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tw1F.js`|`tw1F`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tyF/.js`|`tyF/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tyqt.js`|`tyqt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tz7a.js`|`tz7a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/tzQa.js`|`tzQa`|Chưa rà|—|—|—|—|
|`study/main/compact-app/u1B6.js`|`u1B6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/u3GI.js`|`u3GI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/u7so.js`|`u7so`|Chưa rà|—|—|—|—|
|`study/main/compact-app/u8Dt.js`|`u8Dt`|Chưa rà|—|—|—|—|
|`study/main/compact-app/u8m.js`|`/u8m`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uCqB.js`|`uCqB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uDA5.js`|`uDA5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uEye.js`|`uEye`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uGL5.js`|`uGL5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uGsb.js`|`uGsb`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uGxW.js`|`uGxW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uKL.js`|`/uKL`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uPFD.js`|`uPFD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uS0h.js`|`uS0h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uUJ2.js`|`uUJ2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uXwI.js`|`uXwI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uY9E.js`|`uY9E`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uc56.js`|`uc56`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ugmf.js`|`ugmf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uhyp.js`|`uhyp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/unoy.js`|`unoy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/upxf.js`|`upxf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uz9x.js`|`uz9x`|Chưa rà|—|—|—|—|
|`study/main/compact-app/uzza.js`|`uzza`|Chưa rà|—|—|—|—|
|`study/main/compact-app/v+6i.js`|`v+6i`|Chưa rà|—|—|—|—|
|`study/main/compact-app/v3F4.js`|`v3F4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vEfZ.js`|`vEfZ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vGAS.js`|`vGAS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vI6n.js`|`vI6n`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vKQV.js`|`vKQV`|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-43)|—|
|`study/main/compact-app/vLG3.js`|`vLG3`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vLI4.js`|`vLI4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vOMg.js`|`vOMg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vQl5.js`|`vQl5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vVsD.js`|`vVsD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vWb7.js`|`vWb7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vaA1.js`|`vaA1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vcpE.js`|`vcpE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vij2.js`|`vij2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vlOe.js`|`vlOe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vm8v.js`|`vm8v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vqFq.js`|`vqFq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vqv6.js`|`vqv6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vuPs.js`|`vuPs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vv+d.js`|`vv+d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vwnU.js`|`vwnU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vx7K.js`|`vx7K`|Chưa rà|—|—|—|—|
|`study/main/compact-app/vywi.js`|`vywi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/w+BW.js`|`w+BW`|Chưa rà|—|—|—|—|
|`study/main/compact-app/w+qe.js`|`w+qe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/w4Em.js`|`w4Em`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/compact-app/w65a.js`|`w65a`|Chưa rà|—|—|—|—|
|`study/main/compact-app/w7YG.js`|`w7YG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wC+q.js`|`wC+q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wDZU.js`|`wDZU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wE6v.js`|`wE6v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wH4e.js`|`wH4e`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wJg7.js`|`wJg7`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wOUG.js`|`wOUG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wPi9.js`|`wPi9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wQk9.js`|`wQk9`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wZgz.js`|`wZgz`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wa6b.js`|`wa6b`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wb9o.js`|`wb9o`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wbyO.js`|`wbyO`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wd/R.js`|`wd/R`|Chưa rà|—|—|—|—|
|`study/main/compact-app/weDm.js`|`weDm`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wf1C.js`|`wf1C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wgn/.js`|`wgn/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wjUw.js`|`wjUw`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wlki.js`|`wlki`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wnmJ.js`|`wnmJ`|Chưa rà|—|—|—|—|
|`study/main/compact-app/woEG.js`|`woEG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/woLD.js`|`woLD`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wpAK.js`|`wpAK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wti/.js`|`wti/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wudS.js`|`wudS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wwNE.js`|`wwNE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wwx5.js`|`wwx5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wxP5.js`|`wxP5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wxPg.js`|`wxPg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/wyyi.js`|`wyyi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/x5b+.js`|`x5b+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/x6di.js`|`x6di`|Chưa rà|—|—|—|—|
|`study/main/compact-app/x6pH.js`|`x6pH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/x7vS.js`|`x7vS`|Chưa rà|—|—|—|—|
|`study/main/compact-app/x8M/.js`|`x8M/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xBZi.js`|`xBZi`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xDBR.js`|`xDBR`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xDWy.js`|`xDWy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xE0C.js`|`xE0C`|Trùng đoạn|Trùng [internal/desktop/sticker_suggestion.go](internal/desktop/sticker_suggestion.go)|Trùng [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[1](docs/JS-EVIDENCE.md#media-41)|—|
|`study/main/compact-app/xHNP.js`|`xHNP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xI/L.js`|`xI/L`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xM06.js`|`xM06`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xOsE.js`|`xOsE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xQB0.js`|`xQB0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xS/Y.js`|`xS/Y`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xSEg.js`|`xSEg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xWV+.js`|`xWV+`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xYFP.js`|`xYFP`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xZGU.js`|`xZGU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xhez.js`|`xhez`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xiUK.js`|`xiUK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xk4V.js`|`xk4V`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xkKp.js`|`xkKp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xrYK.js`|`xrYK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xren.js`|`xren`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xs3f.js`|`xs3f`|Chưa rà|—|—|—|—|
|`study/main/compact-app/xwgV.js`|`xwgV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y/9v.js`|`y/9v`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y1Ha.js`|`y1Ha`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y1pI.js`|`y1pI`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y2BY.js`|`y2BY`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y2c/.js`|`y2c/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/y5o0.js`|`y5o0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yBqK.js`|`yBqK`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yESH.js`|`yESH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yGk4.js`|`yGk4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yIPx.js`|`yIPx`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yJ/d.js`|`yJ/d`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yL2j.js`|`yL2j`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yPMs.js`|`yPMs`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yUG0.js`|`yUG0`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ybvB.js`|`ybvB`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ydHo.js`|`ydHo`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yevd.js`|`yevd`|Rỗng|—|—|—|—|
|`study/main/compact-app/ygl6.js`|`ygl6`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yi2h.js`|`yi2h`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yiHG.js`|`yiHG`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yjQn.js`|`yjQn`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yn/z.js`|`yn/z`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yoRg.js`|`yoRg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yspg.js`|`yspg`|Chưa rà|—|—|—|—|
|`study/main/compact-app/ywxf.js`|`ywxf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yyar.js`|`yyar`|Chưa rà|—|—|—|—|
|`study/main/compact-app/yzvR.js`|`yzvR`|Trùng đoạn|Trùng [internal/desktop/sticker_suggestion.go](internal/desktop/sticker_suggestion.go)|Trùng [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[1](docs/JS-EVIDENCE.md#media-39)|—|
|`study/main/compact-app/z+cp.js`|`z+cp`|Chưa rà|—|—|—|—|
|`study/main/compact-app/z0W2.js`|`z0W2`|Chưa rà|—|—|—|—|
|`study/main/compact-app/z1FC.js`|`z1FC`|Chưa rà|—|—|—|—|
|`study/main/compact-app/z3Vd.js`|`z3Vd`|Chưa rà|—|—|—|—|
|`study/main/compact-app/z9IH.js`|`z9IH`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zBJ4.js`|`zBJ4`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zCWU.js`|`zCWU`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zDI/.js`|`zDI/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zFSh.js`|`zFSh`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zG0N.js`|`zG0N`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zHGf.js`|`zHGf`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zITq.js`|`zITq`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zIz5.js`|`zIz5`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zJ3C.js`|`zJ3C`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zNa/.js`|`zNa/`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zOht.js`|`zOht`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zRF1.js`|`zRF1`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zSpu.js`|`zSpu`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zW0p.js`|`zW0p`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zYur.js`|`zYur`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zbeE.js`|`zbeE`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zcRy.js`|`zcRy`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zcZF.js`|`zcZF`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zeLT.js`|`zeLT`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zheM.js`|`zheM`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zk60.js`|`zk60`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zm+Q.js`|`zm+Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zoYe.js`|`zoYe`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zs10.js`|`zs10`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zw3Q.js`|`zw3Q`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zwAV.js`|`zwAV`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zx6S.js`|`zx6S`|Chưa rà|—|—|—|—|
|`study/main/compact-app/zyBB.js`|`zyBB`|Chưa rà|—|—|—|—|

### Webpack main

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/++DX.js`|`++DX`|Chưa rà|—|—|—|—|
|`study/main/main/+2Bm.js`|`+2Bm`|Chưa rà|—|—|—|—|
|`study/main/main/+6XX.js`|`+6XX`|Chưa rà|—|—|—|—|
|`study/main/main/+70+.js`|`+70+`|Chưa rà|—|—|—|—|
|`study/main/main/+B3J.js`|`+B3J`|Chưa rà|—|—|—|—|
|`study/main/main/+BzL.js`|`+BzL`|Chưa rà|—|—|—|—|
|`study/main/main/+ExH.js`|`+ExH`|Chưa rà|—|—|—|—|
|`study/main/main/+IkF.js`|`+IkF`|Chưa rà|—|—|—|—|
|`study/main/main/+KAc.js`|`+KAc`|Chưa rà|—|—|—|—|
|`study/main/main/+VNs.js`|`+VNs`|Chưa rà|—|—|—|—|
|`study/main/main/+Xmx.js`|`+Xmx`|Chưa rà|—|—|—|—|
|`study/main/main/+Y8L.js`|`+Y8L`|Rỗng|—|—|—|—|
|`study/main/main/+a6j.js`|`+a6j`|Chưa rà|—|—|—|—|
|`study/main/main/+bpH.js`|`+bpH`|Chưa rà|—|—|—|—|
|`study/main/main/+iTJ.js`|`+iTJ`|Chưa rà|—|—|—|—|
|`study/main/main/+oe+.js`|`+oe+`|Chưa rà|—|—|—|—|
|`study/main/main/+s0g.js`|`+s0g`|Chưa rà|—|—|—|—|
|`study/main/main/+v1w.js`|`+v1w`|Chưa rà|—|—|—|—|
|`study/main/main/+vB.js`|`/+vB`|Chưa rà|—|—|—|—|
|`study/main/main/+xF/.js`|`+xF/`|Chưa rà|—|—|—|—|
|`study/main/main/+ypH.js`|`+ypH`|Chưa rà|—|—|—|—|
|`study/main/main/+zQT.js`|`+zQT`|Chưa rà|—|—|—|—|
|`study/main/main/0/QM.js`|`0/QM`|Chưa rà|—|—|—|—|
|`study/main/main/01J+.js`|`01J+`|Chưa rà|—|—|—|—|
|`study/main/main/01QI.js`|`01QI`|Chưa rà|—|—|—|—|
|`study/main/main/01iK.js`|`01iK`|Chưa rà|—|—|—|—|
|`study/main/main/02Rh.js`|`02Rh`|Chưa rà|—|—|—|—|
|`study/main/main/03A+.js`|`03A+`|Chưa rà|—|—|—|—|
|`study/main/main/03L0.js`|`03L0`|Chưa rà|—|—|—|—|
|`study/main/main/049t.js`|`049t`|Chưa rà|—|—|—|—|
|`study/main/main/05Su.js`|`05Su`|Chưa rà|—|—|—|—|
|`study/main/main/05og.js`|`05og`|Chưa rà|—|—|—|—|
|`study/main/main/0Ake.js`|`0Ake`|Chưa rà|—|—|—|—|
|`study/main/main/0B28.js`|`0B28`|Chưa rà|—|—|—|—|
|`study/main/main/0BK2.js`|`0BK2`|Chưa rà|—|—|—|—|
|`study/main/main/0CSc.js`|`0CSc`|Chưa rà|—|—|—|—|
|`study/main/main/0DTg.js`|`0DTg`|Chưa rà|—|—|—|—|
|`study/main/main/0Dky.js`|`0Dky`|Chưa rà|—|—|—|—|
|`study/main/main/0EaC.js`|`0EaC`|Chưa rà|—|—|—|—|
|`study/main/main/0GbY.js`|`0GbY`|Chưa rà|—|—|—|—|
|`study/main/main/0Grr.js`|`0Grr`|Chưa rà|—|—|—|—|
|`study/main/main/0ILG.js`|`0ILG`|Chưa rà|—|—|—|—|
|`study/main/main/0J5m.js`|`0J5m`|Chưa rà|—|—|—|—|
|`study/main/main/0K3V.js`|`0K3V`|Chưa rà|—|—|—|—|
|`study/main/main/0Kvb.js`|`0Kvb`|Rỗng|—|—|—|—|
|`study/main/main/0LLG.js`|`0LLG`|Chưa rà|—|—|—|—|
|`study/main/main/0MlU.js`|`0MlU`|Chưa rà|—|—|—|—|
|`study/main/main/0SSS.js`|`0SSS`|Chưa rà|—|—|—|—|
|`study/main/main/0eef.js`|`0eef`|Chưa rà|—|—|—|—|
|`study/main/main/0mo+.js`|`0mo+`|Chưa rà|—|—|—|—|
|`study/main/main/0obb.js`|`0obb`|Chưa rà|—|—|—|—|
|`study/main/main/0p4.js`|`/0p4`|Chưa rà|—|—|—|—|
|`study/main/main/0r+I.js`|`0r+I`|Chưa rà|—|—|—|—|
|`study/main/main/0tRk.js`|`0tRk`|Chưa rà|—|—|—|—|
|`study/main/main/0tek.js`|`0tek`|Chưa rà|—|—|—|—|
|`study/main/main/0yT8.js`|`0yT8`|Chưa rà|—|—|—|—|
|`study/main/main/0yx7.js`|`0yx7`|Chưa rà|—|—|—|—|
|`study/main/main/1144.js`|`1144`|Chưa rà|—|—|—|—|
|`study/main/main/128V.js`|`128V`|Chưa rà|—|—|—|—|
|`study/main/main/12fL.js`|`12fL`|Chưa rà|—|—|—|—|
|`study/main/main/14cR.js`|`14cR`|Chưa rà|—|—|—|—|
|`study/main/main/18td.js`|`18td`|Chưa rà|—|—|—|—|
|`study/main/main/1Ap1.js`|`1Ap1`|Chưa rà|—|—|—|—|
|`study/main/main/1BPm.js`|`1BPm`|Chưa rà|—|—|—|—|
|`study/main/main/1Ce+.js`|`1Ce+`|Chưa rà|—|—|—|—|
|`study/main/main/1IRP.js`|`1IRP`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#desktop-34)|—|
|`study/main/main/1KIl.js`|`1KIl`|Chưa rà|—|—|—|—|
|`study/main/main/1M1j.js`|`1M1j`|Chưa rà|—|—|—|—|
|`study/main/main/1UUk.js`|`1UUk`|Chưa rà|—|—|—|—|
|`study/main/main/1bAp.js`|`1bAp`|Chưa rà|—|—|—|—|
|`study/main/main/1bwY.js`|`1bwY`|Chưa rà|—|—|—|—|
|`study/main/main/1izf.js`|`1izf`|Chưa rà|—|—|—|—|
|`study/main/main/1jOq.js`|`1jOq`|Chưa rà|—|—|—|—|
|`study/main/main/1jhe.js`|`1jhe`|Chưa rà|—|—|—|—|
|`study/main/main/1pet.js`|`1pet`|Trùng đoạn|Trùng [internal/desktop/forward_dialog_ui.go](internal/desktop/forward_dialog_ui.go)|—|[1](docs/JS-EVIDENCE.md#continuity-27)|—|
|`study/main/main/1ppg.js`|`1ppg`|Chưa rà|—|—|—|—|
|`study/main/main/1rYy.js`|`1rYy`|Chưa rà|—|—|—|—|
|`study/main/main/1uat.js`|`1uat`|Chưa rà|—|—|—|—|
|`study/main/main/1vzR.js`|`1vzR`|Chưa rà|—|—|—|—|
|`study/main/main/1xZ4.js`|`1xZ4`|Chưa rà|—|—|—|—|
|`study/main/main/1ySu.js`|`1ySu`|Chưa rà|—|—|—|—|
|`study/main/main/1zRc.js`|`1zRc`|Chưa rà|—|—|—|—|
|`study/main/main/2/Sm.js`|`2/Sm`|Chưa rà|—|—|—|—|
|`study/main/main/20K7.js`|`20K7`|Chưa rà|—|—|—|—|
|`study/main/main/21+H.js`|`21+H`|Chưa rà|—|—|—|—|
|`study/main/main/21kQ.js`|`21kQ`|Chưa rà|—|—|—|—|
|`study/main/main/23r2.js`|`23r2`|Chưa rà|—|—|—|—|
|`study/main/main/25cM.js`|`25cM`|Chưa rà|—|—|—|—|
|`study/main/main/274U.js`|`274U`|Chưa rà|—|—|—|—|
|`study/main/main/28Sj.js`|`28Sj`|Chưa rà|—|—|—|—|
|`study/main/main/2CPU.js`|`2CPU`|Chưa rà|—|—|—|—|
|`study/main/main/2DWE.js`|`2DWE`|Chưa rà|—|—|—|—|
|`study/main/main/2FI6.js`|`2FI6`|Chưa rà|—|—|—|—|
|`study/main/main/2Iqx.js`|`2Iqx`|Chưa rà|—|—|—|—|
|`study/main/main/2K8J.js`|`2K8J`|Chưa rà|—|—|—|—|
|`study/main/main/2LKJ.js`|`2LKJ`|Chưa rà|—|—|—|—|
|`study/main/main/2Lu3.js`|`2Lu3`|Chưa rà|—|—|—|—|
|`study/main/main/2NuI.js`|`2NuI`|Chưa rà|—|—|—|—|
|`study/main/main/2PnI.js`|`2PnI`|Chưa rà|—|—|—|—|
|`study/main/main/2WTX.js`|`2WTX`|Chưa rà|—|—|—|—|
|`study/main/main/2Wib.js`|`2Wib`|Chưa rà|—|—|—|—|
|`study/main/main/2X0m.js`|`2X0m`|Chưa rà|—|—|—|—|
|`study/main/main/2Y26.js`|`2Y26`|Chưa rà|—|—|—|—|
|`study/main/main/2YgE.js`|`2YgE`|Chưa rà|—|—|—|—|
|`study/main/main/2ZVj.js`|`2ZVj`|Chưa rà|—|—|—|—|
|`study/main/main/2eww.js`|`2eww`|Chưa rà|—|—|—|—|
|`study/main/main/2fjn.js`|`2fjn`|Chưa rà|—|—|—|—|
|`study/main/main/2gN3.js`|`2gN3`|Chưa rà|—|—|—|—|
|`study/main/main/2lSo.js`|`2lSo`|Chưa rà|—|—|—|—|
|`study/main/main/2oRo.js`|`2oRo`|Chưa rà|—|—|—|—|
|`study/main/main/2ocd.js`|`2ocd`|Chưa rà|—|—|—|—|
|`study/main/main/2tC6.js`|`2tC6`|Chưa rà|—|—|—|—|
|`study/main/main/2v94.js`|`2v94`|Chưa rà|—|—|—|—|
|`study/main/main/2vBO.js`|`2vBO`|Chưa rà|—|—|—|—|
|`study/main/main/2xh+.js`|`2xh+`|Chưa rà|—|—|—|—|
|`study/main/main/2ykv.js`|`2ykv`|Chưa rà|—|—|—|—|
|`study/main/main/3/zD.js`|`3/zD`|Chưa rà|—|—|—|—|
|`study/main/main/32fw.js`|`32fw`|Chưa rà|—|—|—|—|
|`study/main/main/38ra.js`|`38ra`|Chưa rà|—|—|—|—|
|`study/main/main/3ASw.js`|`3ASw`|Chưa rà|—|—|—|—|
|`study/main/main/3BRs.js`|`3BRs`|Chưa rà|—|—|—|—|
|`study/main/main/3BU/.js`|`3BU/`|Chưa rà|—|—|—|—|
|`study/main/main/3CCM.js`|`3CCM`|Chưa rà|—|—|—|—|
|`study/main/main/3E1r.js`|`3E1r`|Chưa rà|—|—|—|—|
|`study/main/main/3EqI.js`|`3EqI`|Chưa rà|—|—|—|—|
|`study/main/main/3Fdi.js`|`3Fdi`|Chưa rà|—|—|—|—|
|`study/main/main/3HS5.js`|`3HS5`|Chưa rà|—|—|—|—|
|`study/main/main/3JDX.js`|`3JDX`|Chưa rà|—|—|—|—|
|`study/main/main/3JnH.js`|`3JnH`|Chưa rà|—|—|—|—|
|`study/main/main/3M73.js`|`3M73`|Chưa rà|—|—|—|—|
|`study/main/main/3Q1S.js`|`3Q1S`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#sync-126)|—|
|`study/main/main/3YKu.js`|`3YKu`|Chưa rà|—|—|—|—|
|`study/main/main/3Zc2.js`|`3Zc2`|Chưa rà|—|—|—|—|
|`study/main/main/3aC2.js`|`3aC2`|Chưa rà|—|—|—|—|
|`study/main/main/3dTn.js`|`3dTn`|Đã đọc đoạn|[internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go), [internal/desktop/popout_chat.go](internal/desktop/popout_chat.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go) +2|—|[10](docs/JS-EVIDENCE.md#desktop-35)|—|
|`study/main/main/3egv.js`|`3egv`|Chưa rà|—|—|—|—|
|`study/main/main/3gAZ.js`|`3gAZ`|Chưa rà|—|—|—|—|
|`study/main/main/3jWV.js`|`3jWV`|Chưa rà|—|—|—|—|
|`study/main/main/3lC6.js`|`3lC6`|Chưa rà|—|—|—|—|
|`study/main/main/3mZS.js`|`3mZS`|Chưa rà|—|—|—|—|
|`study/main/main/3oo.js`|`/3oo`|Chưa rà|—|—|—|—|
|`study/main/main/3rD7.js`|`3rD7`|Chưa rà|—|—|—|—|
|`study/main/main/3t1t.js`|`3t1t`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[4](docs/JS-EVIDENCE.md#desktop-44)|—|
|`study/main/main/3tO9.js`|`3tO9`|Chưa rà|—|—|—|—|
|`study/main/main/3xbP.js`|`3xbP`|Chưa rà|—|—|—|—|
|`study/main/main/3xbU.js`|`3xbU`|Chưa rà|—|—|—|—|
|`study/main/main/3y9D.js`|`3y9D`|Chưa rà|—|—|—|—|
|`study/main/main/3yyI.js`|`3yyI`|Chưa rà|—|—|—|—|
|`study/main/main/41fb.js`|`41fb`|Chưa rà|—|—|—|—|
|`study/main/main/43XQ.js`|`43XQ`|Chưa rà|—|—|—|—|
|`study/main/main/44Ds.js`|`44Ds`|Chưa rà|—|—|—|—|
|`study/main/main/49sm.js`|`49sm`|Chưa rà|—|—|—|—|
|`study/main/main/49vF.js`|`49vF`|Chưa rà|—|—|—|—|
|`study/main/main/4BKS.js`|`4BKS`|Chưa rà|—|—|—|—|
|`study/main/main/4EzS.js`|`4EzS`|Chưa rà|—|—|—|—|
|`study/main/main/4FDZ.js`|`4FDZ`|Chưa rà|—|—|—|—|
|`study/main/main/4Fvh.js`|`4Fvh`|Chưa rà|—|—|—|—|
|`study/main/main/4IGy.js`|`4IGy`|Chưa rà|—|—|—|—|
|`study/main/main/4JQ2.js`|`4JQ2`|Chưa rà|—|—|—|—|
|`study/main/main/4KIH.js`|`4KIH`|Chưa rà|—|—|—|—|
|`study/main/main/4M5b.js`|`4M5b`|Chưa rà|—|—|—|—|
|`study/main/main/4MRP.js`|`4MRP`|Chưa rà|—|—|—|—|
|`study/main/main/4MV3.js`|`4MV3`|Chưa rà|—|—|—|—|
|`study/main/main/4MXQ.js`|`4MXQ`|Chưa rà|—|—|—|—|
|`study/main/main/4Ng7.js`|`4Ng7`|Chưa rà|—|—|—|—|
|`study/main/main/4Nnr.js`|`4Nnr`|Chưa rà|—|—|—|—|
|`study/main/main/4UAn.js`|`4UAn`|Chưa rà|—|—|—|—|
|`study/main/main/4W8N.js`|`4W8N`|Chưa rà|—|—|—|—|
|`study/main/main/4aTI.js`|`4aTI`|Chưa rà|—|—|—|—|
|`study/main/main/4bvL.js`|`4bvL`|Chưa rà|—|—|—|—|
|`study/main/main/4dK9.js`|`4dK9`|Chưa rà|—|—|—|—|
|`study/main/main/4dM4.js`|`4dM4`|Chưa rà|—|—|—|—|
|`study/main/main/4dOw.js`|`4dOw`|Chưa rà|—|—|—|—|
|`study/main/main/4eKN.js`|`4eKN`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-40)|—|
|`study/main/main/4f7m.js`|`4f7m`|Chưa rà|—|—|—|—|
|`study/main/main/4gu/.js`|`4gu/`|Chưa rà|—|—|—|—|
|`study/main/main/4kuk.js`|`4kuk`|Chưa rà|—|—|—|—|
|`study/main/main/4nQL.js`|`4nQL`|Chưa rà|—|—|—|—|
|`study/main/main/4opB.js`|`4opB`|Chưa rà|—|—|—|—|
|`study/main/main/4s0M.js`|`4s0M`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/4u4X.js`|`4u4X`|Chưa rà|—|—|—|—|
|`study/main/main/4uTw.js`|`4uTw`|Chưa rà|—|—|—|—|
|`study/main/main/4xfT.js`|`4xfT`|Chưa rà|—|—|—|—|
|`study/main/main/5CD3.js`|`5CD3`|Chưa rà|—|—|—|—|
|`study/main/main/5DYu.js`|`5DYu`|Chưa rà|—|—|—|—|
|`study/main/main/5Dpc.js`|`5Dpc`|Chưa rà|—|—|—|—|
|`study/main/main/5FGm.js`|`5FGm`|Chưa rà|—|—|—|—|
|`study/main/main/5FLv.js`|`5FLv`|Chưa rà|—|—|—|—|
|`study/main/main/5Lcj.js`|`5Lcj`|Chưa rà|—|—|—|—|
|`study/main/main/5Mby.js`|`5Mby`|Chưa rà|—|—|—|—|
|`study/main/main/5Mf1.js`|`5Mf1`|Rỗng|—|—|—|—|
|`study/main/main/5NUA.js`|`5NUA`|Chưa rà|—|—|—|—|
|`study/main/main/5QCG.js`|`5QCG`|Chưa rà|—|—|—|—|
|`study/main/main/5U9b.js`|`5U9b`|Đã đọc hết JS|[internal/desktop/stickers.go](internal/desktop/stickers.go)|—|[1](docs/JS-EVIDENCE.md#media-42)|—|
|`study/main/main/5VbW.js`|`5VbW`|Chưa rà|—|—|—|—|
|`study/main/main/5WRQ.js`|`5WRQ`|Chưa rà|—|—|—|—|
|`study/main/main/5Z56.js`|`5Z56`|Chưa rà|—|—|—|—|
|`study/main/main/5hvy.js`|`5hvy`|Chưa rà|—|—|—|—|
|`study/main/main/5jQd.js`|`5jQd`|Chưa rà|—|—|—|—|
|`study/main/main/5kXv.js`|`5kXv`|Chưa rà|—|—|—|—|
|`study/main/main/5l/R.js`|`5l/R`|Chưa rà|—|—|—|—|
|`study/main/main/5otL.js`|`5otL`|Chưa rà|—|—|—|—|
|`study/main/main/5qNt.js`|`5qNt`|Chưa rà|—|—|—|—|
|`study/main/main/5t13.js`|`5t13`|Chưa rà|—|—|—|—|
|`study/main/main/5twq.js`|`5twq`|Chưa rà|—|—|—|—|
|`study/main/main/5wAm.js`|`5wAm`|Chưa rà|—|—|—|—|
|`study/main/main/5yyt.js`|`5yyt`|Chưa rà|—|—|—|—|
|`study/main/main/6+QB.js`|`6+QB`|Chưa rà|—|—|—|—|
|`study/main/main/60ZI.js`|`60ZI`|Chưa rà|—|—|—|—|
|`study/main/main/61s5.js`|`61s5`|Chưa rà|—|—|—|—|
|`study/main/main/65M3.js`|`65M3`|Chưa rà|—|—|—|—|
|`study/main/main/68O6.js`|`68O6`|Chưa rà|—|—|—|—|
|`study/main/main/6A67.js`|`6A67`|Chưa rà|—|—|—|—|
|`study/main/main/6B0Y.js`|`6B0Y`|Chưa rà|—|—|—|—|
|`study/main/main/6CuU.js`|`6CuU`|Chưa rà|—|—|—|—|
|`study/main/main/6JJz.js`|`6JJz`|Chưa rà|—|—|—|—|
|`study/main/main/6JNq.js`|`6JNq`|Chưa rà|—|—|—|—|
|`study/main/main/6Jqm.js`|`6Jqm`|Chưa rà|—|—|—|—|
|`study/main/main/6LL1.js`|`6LL1`|Chưa rà|—|—|—|—|
|`study/main/main/6LSI.js`|`6LSI`|Chưa rà|—|—|—|—|
|`study/main/main/6Lm6.js`|`6Lm6`|Chưa rà|—|—|—|—|
|`study/main/main/6VjU.js`|`6VjU`|Chưa rà|—|—|—|—|
|`study/main/main/6Wuh.js`|`6Wuh`|Chưa rà|—|—|—|—|
|`study/main/main/6YBh.js`|`6YBh`|Chưa rà|—|—|—|—|
|`study/main/main/6cOH.js`|`6cOH`|Chưa rà|—|—|—|—|
|`study/main/main/6cSt.js`|`6cSt`|Chưa rà|—|—|—|—|
|`study/main/main/6gxp.js`|`6gxp`|Đã đọc đoạn|[internal/desktop/photo_ocr.go](internal/desktop/photo_ocr.go), [internal/desktop/photo_ocr_backend.go](internal/desktop/photo_ocr_backend.go)|—|[2](docs/JS-EVIDENCE.md#media-32)|—|
|`study/main/main/6i1E.js`|`6i1E`|Chưa rà|—|—|—|—|
|`study/main/main/6ivO.js`|`6ivO`|Chưa rà|—|—|—|—|
|`study/main/main/6pNU.js`|`6pNU`|Chưa rà|—|—|—|—|
|`study/main/main/6rD8.js`|`6rD8`|Chưa rà|—|—|—|—|
|`study/main/main/6sNl.js`|`6sNl`|Chưa rà|—|—|—|—|
|`study/main/main/6sVZ.js`|`6sVZ`|Chưa rà|—|—|—|—|
|`study/main/main/6xEa.js`|`6xEa`|Chưa rà|—|—|—|—|
|`study/main/main/6zt4.js`|`6zt4`|Chưa rà|—|—|—|—|
|`study/main/main/7+yl.js`|`7+yl`|Chưa rà|—|—|—|—|
|`study/main/main/7/DV.js`|`7/DV`|Chưa rà|—|—|—|—|
|`study/main/main/7/eu.js`|`7/eu`|Chưa rà|—|—|—|—|
|`study/main/main/73sK.js`|`73sK`|Chưa rà|—|—|—|—|
|`study/main/main/75G/.js`|`75G/`|Đã đọc đoạn|[internal/desktop/photo_session.go](internal/desktop/photo_session.go)|—|[1](docs/JS-EVIDENCE.md#media-31)|—|
|`study/main/main/75pU.js`|`75pU`|Chưa rà|—|—|—|—|
|`study/main/main/7BEM.js`|`7BEM`|Chưa rà|—|—|—|—|
|`study/main/main/7BjC.js`|`7BjC`|Chưa rà|—|—|—|—|
|`study/main/main/7C5Q.js`|`7C5Q`|Chưa rà|—|—|—|—|
|`study/main/main/7C8f.js`|`7C8f`|Chưa rà|—|—|—|—|
|`study/main/main/7ES9.js`|`7ES9`|Chưa rà|—|—|—|—|
|`study/main/main/7FSS.js`|`7FSS`|Chưa rà|—|—|—|—|
|`study/main/main/7FfU.js`|`7FfU`|Chưa rà|—|—|—|—|
|`study/main/main/7G0M.js`|`7G0M`|Chưa rà|—|—|—|—|
|`study/main/main/7HXX.js`|`7HXX`|Chưa rà|—|—|—|—|
|`study/main/main/7HdG.js`|`7HdG`|Chưa rà|—|—|—|—|
|`study/main/main/7Ne3.js`|`7Ne3`|Chưa rà|—|—|—|—|
|`study/main/main/7ONp.js`|`7ONp`|Chưa rà|—|—|—|—|
|`study/main/main/7QoZ.js`|`7QoZ`|Chưa rà|—|—|—|—|
|`study/main/main/7WL4.js`|`7WL4`|Chưa rà|—|—|—|—|
|`study/main/main/7ZiO.js`|`7ZiO`|Chưa rà|—|—|—|—|
|`study/main/main/7a1n.js`|`7a1n`|Chưa rà|—|—|—|—|
|`study/main/main/7aV9.js`|`7aV9`|Chưa rà|—|—|—|—|
|`study/main/main/7aVv.js`|`7aVv`|Chưa rà|—|—|—|—|
|`study/main/main/7cSL.js`|`7cSL`|Chưa rà|—|—|—|—|
|`study/main/main/7hp0.js`|`7hp0`|Chưa rà|—|—|—|—|
|`study/main/main/7ikU.js`|`7ikU`|Chưa rà|—|—|—|—|
|`study/main/main/7isL.js`|`7isL`|Chưa rà|—|—|—|—|
|`study/main/main/7jJJ.js`|`7jJJ`|Chưa rà|—|—|—|—|
|`study/main/main/7ngN.js`|`7ngN`|Chưa rà|—|—|—|—|
|`study/main/main/7plT.js`|`7plT`|Chưa rà|—|—|—|—|
|`study/main/main/7ubj.js`|`7ubj`|Chưa rà|—|—|—|—|
|`study/main/main/7wvk.js`|`7wvk`|Chưa rà|—|—|—|—|
|`study/main/main/7xKq.js`|`7xKq`|Rỗng|—|—|—|—|
|`study/main/main/8+mo.js`|`8+mo`|Chưa rà|—|—|—|—|
|`study/main/main/8/+R.js`|`8/+R`|Chưa rà|—|—|—|—|
|`study/main/main/8/YW.js`|`8/YW`|Chưa rà|—|—|—|—|
|`study/main/main/813Z.js`|`813Z`|Chưa rà|—|—|—|—|
|`study/main/main/84s5.js`|`84s5`|Chưa rà|—|—|—|—|
|`study/main/main/88j+.js`|`88j+`|Chưa rà|—|—|—|—|
|`study/main/main/89t2.js`|`89t2`|Chưa rà|—|—|—|—|
|`study/main/main/8Ja4.js`|`8Ja4`|Chưa rà|—|—|—|—|
|`study/main/main/8KBr.js`|`8KBr`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[5](docs/JS-EVIDENCE.md#desktop-47)|—|
|`study/main/main/8Mgu.js`|`8Mgu`|Chưa rà|—|—|—|—|
|`study/main/main/8Ml0.js`|`8Ml0`|Chưa rà|—|—|—|—|
|`study/main/main/8OQS.js`|`8OQS`|Chưa rà|—|—|—|—|
|`study/main/main/8R8l.js`|`8R8l`|Chưa rà|—|—|—|—|
|`study/main/main/8Unz.js`|`8Unz`|Chưa rà|—|—|—|—|
|`study/main/main/8YnW.js`|`8YnW`|Chưa rà|—|—|—|—|
|`study/main/main/8l/a.js`|`8l/a`|Chưa rà|—|—|—|—|
|`study/main/main/8mBD.js`|`8mBD`|Chưa rà|—|—|—|—|
|`study/main/main/8qJ3.js`|`8qJ3`|Chưa rà|—|—|—|—|
|`study/main/main/8qo.js`|`/8qo`|Chưa rà|—|—|—|—|
|`study/main/main/8rBd.js`|`8rBd`|Chưa rà|—|—|—|—|
|`study/main/main/8sx3.js`|`8sx3`|Chưa rà|—|—|—|—|
|`study/main/main/8uGy.js`|`8uGy`|Chưa rà|—|—|—|—|
|`study/main/main/8y2q.js`|`8y2q`|Chưa rà|—|—|—|—|
|`study/main/main/8zvx.js`|`8zvx`|Chưa rà|—|—|—|—|
|`study/main/main/90AE.js`|`90AE`|Chưa rà|—|—|—|—|
|`study/main/main/93I0.js`|`93I0`|Chưa rà|—|—|—|—|
|`study/main/main/9Bc.js`|`/9Bc`|Chưa rà|—|—|—|—|
|`study/main/main/9Gw/.js`|`9Gw/`|Chưa rà|—|—|—|—|
|`study/main/main/9IBd.js`|`9IBd`|Chưa rà|—|—|—|—|
|`study/main/main/9Nap.js`|`9Nap`|Chưa rà|—|—|—|—|
|`study/main/main/9O0R.js`|`9O0R`|Chưa rà|—|—|—|—|
|`study/main/main/9OO9.js`|`9OO9`|Chưa rà|—|—|—|—|
|`study/main/main/9OqN.js`|`9OqN`|Chưa rà|—|—|—|—|
|`study/main/main/9PAm.js`|`9PAm`|Chưa rà|—|—|—|—|
|`study/main/main/9Rf8.js`|`9Rf8`|Chưa rà|—|—|—|—|
|`study/main/main/9Tvc.js`|`9Tvc`|Chưa rà|—|—|—|—|
|`study/main/main/9V4/.js`|`9V4/`|Chưa rà|—|—|—|—|
|`study/main/main/9XwD.js`|`9XwD`|Chưa rà|—|—|—|—|
|`study/main/main/9Xyn.js`|`9Xyn`|Chưa rà|—|—|—|—|
|`study/main/main/9aYe.js`|`9aYe`|Chưa rà|—|—|—|—|
|`study/main/main/9aa.js`|`/9aa`|Chưa rà|—|—|—|—|
|`study/main/main/9aqZ.js`|`9aqZ`|Chưa rà|—|—|—|—|
|`study/main/main/9bYW.js`|`9bYW`|Chưa rà|—|—|—|—|
|`study/main/main/9ggG.js`|`9ggG`|Chưa rà|—|—|—|—|
|`study/main/main/9iYi.js`|`9iYi`|Đã đọc đoạn|[internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go)|—|[2](docs/JS-EVIDENCE.md#desktop-50)|—|
|`study/main/main/9jfX.js`|`9jfX`|Chưa rà|—|—|—|—|
|`study/main/main/9mFM.js`|`9mFM`|Chưa rà|—|—|—|—|
|`study/main/main/9rRi.js`|`9rRi`|Chưa rà|—|—|—|—|
|`study/main/main/9sgf.js`|`9sgf`|Chưa rà|—|—|—|—|
|`study/main/main/9uVC.js`|`9uVC`|Chưa rà|—|—|—|—|
|`study/main/main/9w.js`|`//9w`|Chưa rà|—|—|—|—|
|`study/main/main/9wsR.js`|`9wsR`|Chưa rà|—|—|—|—|
|`study/main/main/A+xa.js`|`A+xa`|Chưa rà|—|—|—|—|
|`study/main/main/A3j4.js`|`A3j4`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/events.go](internal/desktop/events.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#desktop-51)|—|
|`study/main/main/A6lu.js`|`A6lu`|Chưa rà|—|—|—|—|
|`study/main/main/A90E.js`|`A90E`|Chưa rà|—|—|—|—|
|`study/main/main/A9aV.js`|`A9aV`|Chưa rà|—|—|—|—|
|`study/main/main/ACij.js`|`ACij`|Chưa rà|—|—|—|—|
|`study/main/main/ADpw.js`|`ADpw`|Chưa rà|—|—|—|—|
|`study/main/main/AH6j.js`|`AH6j`|Chưa rà|—|—|—|—|
|`study/main/main/AJMc.js`|`AJMc`|Chưa rà|—|—|—|—|
|`study/main/main/AJmJ.js`|`AJmJ`|Chưa rà|—|—|—|—|
|`study/main/main/ALsQ.js`|`ALsQ`|Chưa rà|—|—|—|—|
|`study/main/main/AM7I.js`|`AM7I`|Chưa rà|—|—|—|—|
|`study/main/main/AP2z.js`|`AP2z`|Chưa rà|—|—|—|—|
|`study/main/main/AQ68.js`|`AQ68`|Chưa rà|—|—|—|—|
|`study/main/main/AYnS.js`|`AYnS`|Chưa rà|—|—|—|—|
|`study/main/main/AZz7.js`|`AZz7`|Chưa rà|—|—|—|—|
|`study/main/main/Acu+.js`|`Acu+`|Chưa rà|—|—|—|—|
|`study/main/main/AhDZ.js`|`AhDZ`|Chưa rà|—|—|—|—|
|`study/main/main/AkcA.js`|`AkcA`|Chưa rà|—|—|—|—|
|`study/main/main/AmFa.js`|`AmFa`|Chưa rà|—|—|—|—|
|`study/main/main/AoYG.js`|`AoYG`|Chưa rà|—|—|—|—|
|`study/main/main/AqL6.js`|`AqL6`|Rỗng|—|—|—|—|
|`study/main/main/AvvY.js`|`AvvY`|Chưa rà|—|—|—|—|
|`study/main/main/B/aH.js`|`B/aH`|Chưa rà|—|—|—|—|
|`study/main/main/B0iT.js`|`B0iT`|Chưa rà|—|—|—|—|
|`study/main/main/B4si.js`|`B4si`|Chưa rà|—|—|—|—|
|`study/main/main/B55N.js`|`B55N`|Chưa rà|—|—|—|—|
|`study/main/main/B6Q+.js`|`B6Q+`|Chưa rà|—|—|—|—|
|`study/main/main/B7ZX.js`|`B7ZX`|Chưa rà|—|—|—|—|
|`study/main/main/B8du.js`|`B8du`|Chưa rà|—|—|—|—|
|`study/main/main/B9Yq.js`|`B9Yq`|Chưa rà|—|—|—|—|
|`study/main/main/BEa3.js`|`BEa3`|Chưa rà|—|—|—|—|
|`study/main/main/BG/A.js`|`BG/A`|Chưa rà|—|—|—|—|
|`study/main/main/BLcC.js`|`BLcC`|Chưa rà|—|—|—|—|
|`study/main/main/BO5E.js`|`BO5E`|Đã đọc đoạn|[internal/desktop/photo_session.go](internal/desktop/photo_session.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go)|—|[1](docs/JS-EVIDENCE.md#media-20)|—|
|`study/main/main/BQH.js`|`/BQH`|Chưa rà|—|—|—|—|
|`study/main/main/BUsq.js`|`BUsq`|Chưa rà|—|—|—|—|
|`study/main/main/BVg3.js`|`BVg3`|Chưa rà|—|—|—|—|
|`study/main/main/BeHJ.js`|`BeHJ`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/Bgp9.js`|`Bgp9`|Chưa rà|—|—|—|—|
|`study/main/main/Bi8H.js`|`Bi8H`|Chưa rà|—|—|—|—|
|`study/main/main/Bjqu.js`|`Bjqu`|Chưa rà|—|—|—|—|
|`study/main/main/Bkv4.js`|`Bkv4`|Chưa rà|—|—|—|—|
|`study/main/main/BoNM.js`|`BoNM`|Chưa rà|—|—|—|—|
|`study/main/main/Bs8V.js`|`Bs8V`|Chưa rà|—|—|—|—|
|`study/main/main/BsJz.js`|`BsJz`|Rỗng|—|—|—|—|
|`study/main/main/Bvld.js`|`Bvld`|Chưa rà|—|—|—|—|
|`study/main/main/ByF4.js`|`ByF4`|Chưa rà|—|—|—|—|
|`study/main/main/C/Cv.js`|`C/Cv`|Chưa rà|—|—|—|—|
|`study/main/main/C1yD.js`|`C1yD`|Chưa rà|—|—|—|—|
|`study/main/main/C9Dv.js`|`C9Dv`|Chưa rà|—|—|—|—|
|`study/main/main/CAh.js`|`/CAh`|Chưa rà|—|—|—|—|
|`study/main/main/CCLH.js`|`CCLH`|Chưa rà|—|—|—|—|
|`study/main/main/CCM8.js`|`CCM8`|Chưa rà|—|—|—|—|
|`study/main/main/CDI/.js`|`CDI/`|Chưa rà|—|—|—|—|
|`study/main/main/CDcE.js`|`CDcE`|Chưa rà|—|—|—|—|
|`study/main/main/CFXL.js`|`CFXL`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#sync-129)|—|
|`study/main/main/CGkH.js`|`CGkH`|Chưa rà|—|—|—|—|
|`study/main/main/CHYU.js`|`CHYU`|Chưa rà|—|—|—|—|
|`study/main/main/CMMN.js`|`CMMN`|Chưa rà|—|—|—|—|
|`study/main/main/CNzg.js`|`CNzg`|Chưa rà|—|—|—|—|
|`study/main/main/CT8L.js`|`CT8L`|Chưa rà|—|—|—|—|
|`study/main/main/CToL.js`|`CToL`|Chưa rà|—|—|—|—|
|`study/main/main/CWO.js`|`/CWO`|Chưa rà|—|—|—|—|
|`study/main/main/CXIs.js`|`CXIs`|Chưa rà|—|—|—|—|
|`study/main/main/CZFA.js`|`CZFA`|Chưa rà|—|—|—|—|
|`study/main/main/CaN7.js`|`CaN7`|Chưa rà|—|—|—|—|
|`study/main/main/Cbgt.js`|`Cbgt`|Chưa rà|—|—|—|—|
|`study/main/main/Cbry.js`|`Cbry`|Chưa rà|—|—|—|—|
|`study/main/main/Cei/.js`|`Cei/`|Chưa rà|—|—|—|—|
|`study/main/main/Cepn.js`|`Cepn`|Chưa rà|—|—|—|—|
|`study/main/main/CgVK.js`|`CgVK`|Chưa rà|—|—|—|—|
|`study/main/main/CjYj.js`|`CjYj`|Chưa rà|—|—|—|—|
|`study/main/main/CjzT.js`|`CjzT`|Chưa rà|—|—|—|—|
|`study/main/main/Cl3U.js`|`Cl3U`|Chưa rà|—|—|—|—|
|`study/main/main/ClZL.js`|`ClZL`|Chưa rà|—|—|—|—|
|`study/main/main/CoRJ.js`|`CoRJ`|Chưa rà|—|—|—|—|
|`study/main/main/Cqa+.js`|`Cqa+`|Chưa rà|—|—|—|—|
|`study/main/main/CtPB.js`|`CtPB`|Chưa rà|—|—|—|—|
|`study/main/main/CwXs.js`|`CwXs`|Chưa rà|—|—|—|—|
|`study/main/main/Cwc5.js`|`Cwc5`|Chưa rà|—|—|—|—|
|`study/main/main/CzCL.js`|`CzCL`|Chưa rà|—|—|—|—|
|`study/main/main/CzQO.js`|`CzQO`|Chưa rà|—|—|—|—|
|`study/main/main/D+M4.js`|`D+M4`|Chưa rà|—|—|—|—|
|`study/main/main/D/8x.js`|`d/8x`|Chưa rà|—|—|—|—|
|`study/main/main/D/JM.js`|`D/JM`|Chưa rà|—|—|—|—|
|`study/main/main/D05a.js`|`D05a`|Chưa rà|—|—|—|—|
|`study/main/main/D1y2.js`|`D1y2`|Chưa rà|—|—|—|—|
|`study/main/main/D5po.js`|`D5po`|Chưa rà|—|—|—|—|
|`study/main/main/D6Dq.js`|`D6Dq`|Chưa rà|—|—|—|—|
|`study/main/main/DA/T.js`|`DA/T`|Chưa rà|—|—|—|—|
|`study/main/main/DAxx.js`|`DAxx`|Chưa rà|—|—|—|—|
|`study/main/main/DDad.js`|`DDad`|Chưa rà|—|—|—|—|
|`study/main/main/DGdo.js`|`DGdo`|Chưa rà|—|—|—|—|
|`study/main/main/DI/x.js`|`DI/x`|Chưa rà|—|—|—|—|
|`study/main/main/DI11.js`|`DI11`|Chưa rà|—|—|—|—|
|`study/main/main/DIvz.js`|`DIvz`|Chưa rà|—|—|—|—|
|`study/main/main/DKr+.js`|`DKr+`|Chưa rà|—|—|—|—|
|`study/main/main/DLc/.js`|`DLc/`|Chưa rà|—|—|—|—|
|`study/main/main/DOut.js`|`DOut`|Chưa rà|—|—|—|—|
|`study/main/main/DPsx.js`|`DPsx`|Chưa rà|—|—|—|—|
|`study/main/main/DRiF.js`|`DRiF`|Chưa rà|—|—|—|—|
|`study/main/main/DSRE.js`|`DSRE`|Chưa rà|—|—|—|—|
|`study/main/main/DSU0.js`|`DSU0`|Chưa rà|—|—|—|—|
|`study/main/main/DWs9.js`|`DWs9`|Chưa rà|—|—|—|—|
|`study/main/main/DY6d.js`|`DY6d`|Chưa rà|—|—|—|—|
|`study/main/main/DadK.js`|`DadK`|Chưa rà|—|—|—|—|
|`study/main/main/DcVv.js`|`DcVv`|Chưa rà|—|—|—|—|
|`study/main/main/DfAL.js`|`DfAL`|Chưa rà|—|—|—|—|
|`study/main/main/DfW2.js`|`DfW2`|Chưa rà|—|—|—|—|
|`study/main/main/Dkky.js`|`Dkky`|Chưa rà|—|—|—|—|
|`study/main/main/DmL7.js`|`DmL7`|Chưa rà|—|—|—|—|
|`study/main/main/Dmvi.js`|`Dmvi`|Chưa rà|—|—|—|—|
|`study/main/main/DoHr.js`|`DoHr`|Chưa rà|—|—|—|—|
|`study/main/main/Dozp.js`|`Dozp`|Chưa rà|—|—|—|—|
|`study/main/main/DrZH.js`|`DrZH`|Chưa rà|—|—|—|—|
|`study/main/main/DxQv.js`|`DxQv`|Chưa rà|—|—|—|—|
|`study/main/main/DzeH.js`|`DzeH`|Chưa rà|—|—|—|—|
|`study/main/main/Dzi0.js`|`Dzi0`|Chưa rà|—|—|—|—|
|`study/main/main/E+lV.js`|`E+lV`|Chưa rà|—|—|—|—|
|`study/main/main/E+oP.js`|`E+oP`|Chưa rà|—|—|—|—|
|`study/main/main/E0aj.js`|`E0aj`|Chưa rà|—|—|—|—|
|`study/main/main/E1OP.js`|`E1OP`|Chưa rà|—|—|—|—|
|`study/main/main/E2jh.js`|`E2jh`|Chưa rà|—|—|—|—|
|`study/main/main/E4JC.js`|`E4JC`|Chưa rà|—|—|—|—|
|`study/main/main/E5wI.js`|`E5wI`|Chưa rà|—|—|—|—|
|`study/main/main/E7+2.js`|`E7+2`|Chưa rà|—|—|—|—|
|`study/main/main/EDx/.js`|`EDx/`|Chưa rà|—|—|—|—|
|`study/main/main/EF7Y.js`|`EF7Y`|Chưa rà|—|—|—|—|
|`study/main/main/EHIF.js`|`EHIF`|Chưa rà|—|—|—|—|
|`study/main/main/EL+l.js`|`EL+l`|Chưa rà|—|—|—|—|
|`study/main/main/ELcG.js`|`ELcG`|Chưa rà|—|—|—|—|
|`study/main/main/EOdZ.js`|`EOdZ`|Chưa rà|—|—|—|—|
|`study/main/main/EOgW.js`|`EOgW`|Chưa rà|—|—|—|—|
|`study/main/main/ERTm.js`|`ERTm`|Chưa rà|—|—|—|—|
|`study/main/main/ERv0.js`|`ERv0`|Chưa rà|—|—|—|—|
|`study/main/main/ETIr.js`|`ETIr`|Chưa rà|—|—|—|—|
|`study/main/main/EXGp.js`|`EXGp`|Chưa rà|—|—|—|—|
|`study/main/main/EYqZ.js`|`EYqZ`|Chưa rà|—|—|—|—|
|`study/main/main/Ebs6.js`|`Ebs6`|Chưa rà|—|—|—|—|
|`study/main/main/Ecau.js`|`Ecau`|Chưa rà|—|—|—|—|
|`study/main/main/Eda3.js`|`Eda3`|Chưa rà|—|—|—|—|
|`study/main/main/EhJb.js`|`EhJb`|Chưa rà|—|—|—|—|
|`study/main/main/EhhY.js`|`EhhY`|Chưa rà|—|—|—|—|
|`study/main/main/Eisa.js`|`Eisa`|Chưa rà|—|—|—|—|
|`study/main/main/EldQ.js`|`EldQ`|Chưa rà|—|—|—|—|
|`study/main/main/EnOv.js`|`EnOv`|Chưa rà|—|—|—|—|
|`study/main/main/EpBk.js`|`EpBk`|Chưa rà|—|—|—|—|
|`study/main/main/Es0I.js`|`Es0I`|Chưa rà|—|—|—|—|
|`study/main/main/Es3m.js`|`Es3m`|Chưa rà|—|—|—|—|
|`study/main/main/Escz.js`|`Escz`|Chưa rà|—|—|—|—|
|`study/main/main/ExA7.js`|`ExA7`|Chưa rà|—|—|—|—|
|`study/main/main/EyGt.js`|`EyGt`|Chưa rà|—|—|—|—|
|`study/main/main/EzpQ.js`|`EzpQ`|Chưa rà|—|—|—|—|
|`study/main/main/F+F2.js`|`F+F2`|Chưa rà|—|—|—|—|
|`study/main/main/F/6a.js`|`F/6a`|Chưa rà|—|—|—|—|
|`study/main/main/F0FE.js`|`F0FE`|Chưa rà|—|—|—|—|
|`study/main/main/F1Ur.js`|`F1Ur`|Chưa rà|—|—|—|—|
|`study/main/main/F58p.js`|`F58p`|Đã đọc đoạn|[internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go), [internal/desktop/crop.go](internal/desktop/crop.go), [internal/desktop/crop_capture_windows.go](internal/desktop/crop_capture_windows.go) +4|[client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go)|[11](docs/JS-EVIDENCE.md#desktop-52)|—|
|`study/main/main/F6qJ.js`|`F6qJ`|Chưa rà|—|—|—|—|
|`study/main/main/F7zN.js`|`F7zN`|Chưa rà|—|—|—|—|
|`study/main/main/F8zz.js`|`F8zz`|Chưa rà|—|—|—|—|
|`study/main/main/FAFm.js`|`FAFm`|Chưa rà|—|—|—|—|
|`study/main/main/FAml.js`|`FAml`|Chưa rà|—|—|—|—|
|`study/main/main/FEqq.js`|`FEqq`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/events.go](internal/desktop/events.go) +12|[client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go)|[19](docs/JS-EVIDENCE.md#desktop-53)|—|
|`study/main/main/FGiv.js`|`FGiv`|Chưa rà|—|—|—|—|
|`study/main/main/FKO5.js`|`FKO5`|Chưa rà|—|—|—|—|
|`study/main/main/FLJb.js`|`FLJb`|Chưa rà|—|—|—|—|
|`study/main/main/FMKJ.js`|`FMKJ`|Chưa rà|—|—|—|—|
|`study/main/main/FPa7.js`|`FPa7`|Rỗng|—|—|—|—|
|`study/main/main/FQ71.js`|`FQ71`|Chưa rà|—|—|—|—|
|`study/main/main/FQX0.js`|`FQX0`|Chưa rà|—|—|—|—|
|`study/main/main/FQYi.js`|`FQYi`|Chưa rà|—|—|—|—|
|`study/main/main/FR3V.js`|`FR3V`|Chưa rà|—|—|—|—|
|`study/main/main/FVWG.js`|`FVWG`|Chưa rà|—|—|—|—|
|`study/main/main/FZoo.js`|`FZoo`|Chưa rà|—|—|—|—|
|`study/main/main/Fba/.js`|`Fba/`|Chưa rà|—|—|—|—|
|`study/main/main/FdZK.js`|`FdZK`|Chưa rà|—|—|—|—|
|`study/main/main/FhPC.js`|`FhPC`|Chưa rà|—|—|—|—|
|`study/main/main/Fixj.js`|`Fixj`|Chưa rà|—|—|—|—|
|`study/main/main/Fjri.js`|`Fjri`|Chưa rà|—|—|—|—|
|`study/main/main/Fnuy.js`|`Fnuy`|Chưa rà|—|—|—|—|
|`study/main/main/FoAr.js`|`FoAr`|Chưa rà|—|—|—|—|
|`study/main/main/FvRu.js`|`FvRu`|Chưa rà|—|—|—|—|
|`study/main/main/G0Uy.js`|`G0Uy`|Chưa rà|—|—|—|—|
|`study/main/main/G2Qt.js`|`G2Qt`|Chưa rà|—|—|—|—|
|`study/main/main/G5d0.js`|`G5d0`|Chưa rà|—|—|—|—|
|`study/main/main/G8qQ.js`|`G8qQ`|Chưa rà|—|—|—|—|
|`study/main/main/GDkl.js`|`GDkl`|Chưa rà|—|—|—|—|
|`study/main/main/GDyq.js`|`GDyq`|Chưa rà|—|—|—|—|
|`study/main/main/GHnx.js`|`GHnx`|Chưa rà|—|—|—|—|
|`study/main/main/GNiM.js`|`GNiM`|Chưa rà|—|—|—|—|
|`study/main/main/GR3I.js`|`GR3I`|Chưa rà|—|—|—|—|
|`study/main/main/GRuw.js`|`GRuw`|Chưa rà|—|—|—|—|
|`study/main/main/GSmh.js`|`GSmh`|Chưa rà|—|—|—|—|
|`study/main/main/GYN9.js`|`GYN9`|Chưa rà|—|—|—|—|
|`study/main/main/GfBU.js`|`GfBU`|Chưa rà|—|—|—|—|
|`study/main/main/GggQ.js`|`GggQ`|Chưa rà|—|—|—|—|
|`study/main/main/GhXk.js`|`GhXk`|Chưa rà|—|—|—|—|
|`study/main/main/GhaG.js`|`GhaG`|Chưa rà|—|—|—|—|
|`study/main/main/GoyQ.js`|`GoyQ`|Chưa rà|—|—|—|—|
|`study/main/main/Gpy1.js`|`Gpy1`|Chưa rà|—|—|—|—|
|`study/main/main/GqU.js`|`/GqU`|Chưa rà|—|—|—|—|
|`study/main/main/Gtd2.js`|`Gtd2`|Chưa rà|—|—|—|—|
|`study/main/main/GwC6.js`|`GwC6`|Chưa rà|—|—|—|—|
|`study/main/main/GwQQ.js`|`GwQQ`|Chưa rà|—|—|—|—|
|`study/main/main/GwxI.js`|`GwxI`|Chưa rà|—|—|—|—|
|`study/main/main/H/Jn.js`|`H/Jn`|Chưa rà|—|—|—|—|
|`study/main/main/H1m/.js`|`H1m/`|Chưa rà|—|—|—|—|
|`study/main/main/H3Rp.js`|`H3Rp`|Chưa rà|—|—|—|—|
|`study/main/main/H6wF.js`|`H6wF`|Chưa rà|—|—|—|—|
|`study/main/main/H8ED.js`|`H8ED`|Chưa rà|—|—|—|—|
|`study/main/main/H8j4.js`|`H8j4`|Chưa rà|—|—|—|—|
|`study/main/main/HChc.js`|`HChc`|Chưa rà|—|—|—|—|
|`study/main/main/HD3z.js`|`HD3z`|Chưa rà|—|—|—|—|
|`study/main/main/HEcb.js`|`HEcb`|Chưa rà|—|—|—|—|
|`study/main/main/HKRm.js`|`HKRm`|Chưa rà|—|—|—|—|
|`study/main/main/HNyo.js`|`HNyo`|Chưa rà|—|—|—|—|
|`study/main/main/HOxn.js`|`HOxn`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/HP3h.js`|`HP3h`|Chưa rà|—|—|—|—|
|`study/main/main/HPcM.js`|`HPcM`|Chưa rà|—|—|—|—|
|`study/main/main/HQRD.js`|`HQRD`|Chưa rà|—|—|—|—|
|`study/main/main/HR1f.js`|`HR1f`|Chưa rà|—|—|—|—|
|`study/main/main/HTMd.js`|`HTMd`|Chưa rà|—|—|—|—|
|`study/main/main/HUeH.js`|`HUeH`|Chưa rà|—|—|—|—|
|`study/main/main/HW/Q.js`|`HW/Q`|Chưa rà|—|—|—|—|
|`study/main/main/HWgd.js`|`HWgd`|Chưa rà|—|—|—|—|
|`study/main/main/HYAF.js`|`HYAF`|Chưa rà|—|—|—|—|
|`study/main/main/HcOx.js`|`HcOx`|Chưa rà|—|—|—|—|
|`study/main/main/Hcke.js`|`Hcke`|Chưa rà|—|—|—|—|
|`study/main/main/Hfa6.js`|`Hfa6`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[4](docs/JS-EVIDENCE.md#desktop-65)|—|
|`study/main/main/HkiG.js`|`HkiG`|Chưa rà|—|—|—|—|
|`study/main/main/HnnB.js`|`HnnB`|Chưa rà|—|—|—|—|
|`study/main/main/HsdT.js`|`HsdT`|Chưa rà|—|—|—|—|
|`study/main/main/HssT.js`|`HssT`|Chưa rà|—|—|—|—|
|`study/main/main/Htpd.js`|`Htpd`|Đã đọc đoạn|[internal/desktop/transfer_recovery.go](internal/desktop/transfer_recovery.go), [internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go)|—|[1](docs/JS-EVIDENCE.md#sync-48)|—|
|`study/main/main/Hvzi.js`|`Hvzi`|Chưa rà|—|—|—|—|
|`study/main/main/I++M.js`|`I++M`|Chưa rà|—|—|—|—|
|`study/main/main/I+eb.js`|`I+eb`|Chưa rà|—|—|—|—|
|`study/main/main/I/5K.js`|`I/5K`|Chưa rà|—|—|—|—|
|`study/main/main/I01J.js`|`I01J`|Chưa rà|—|—|—|—|
|`study/main/main/I2ZF.js`|`I2ZF`|Chưa rà|—|—|—|—|
|`study/main/main/I383.js`|`I383`|Chưa rà|—|—|—|—|
|`study/main/main/I6cF.js`|`I6cF`|Chưa rà|—|—|—|—|
|`study/main/main/I78/.js`|`I78/`|Chưa rà|—|—|—|—|
|`study/main/main/I8vh.js`|`I8vh`|Chưa rà|—|—|—|—|
|`study/main/main/IA/v.js`|`IA/v`|Chưa rà|—|—|—|—|
|`study/main/main/IBX3.js`|`IBX3`|Chưa rà|—|—|—|—|
|`study/main/main/IBtZ.js`|`IBtZ`|Chưa rà|—|—|—|—|
|`study/main/main/IKBN.js`|`IKBN`|Chưa rà|—|—|—|—|
|`study/main/main/IKDA.js`|`IKDA`|Chưa rà|—|—|—|—|
|`study/main/main/IPhx.js`|`IPhx`|Chưa rà|—|—|—|—|
|`study/main/main/IUBu.js`|`IUBu`|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#sync-136)|—|
|`study/main/main/IVHb.js`|`IVHb`|Chưa rà|—|—|—|—|
|`study/main/main/Ib8C.js`|`Ib8C`|Chưa rà|—|—|—|—|
|`study/main/main/IcKz.js`|`IcKz`|Chưa rà|—|—|—|—|
|`study/main/main/Id2.js`|`/Id2`|Chưa rà|—|—|—|—|
|`study/main/main/IeyM.js`|`IeyM`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#desktop-69)|—|
|`study/main/main/Ig2A.js`|`Ig2A`|Chưa rà|—|—|—|—|
|`study/main/main/Ihnb.js`|`Ihnb`|Chưa rà|—|—|—|—|
|`study/main/main/IpTV.js`|`IpTV`|Chưa rà|—|—|—|—|
|`study/main/main/IpiK.js`|`IpiK`|Chưa rà|—|—|—|—|
|`study/main/main/IpzU.js`|`IpzU`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/photo_saved_index.go](internal/desktop/photo_saved_index.go)|—|[5](docs/JS-EVIDENCE.md#sync-56)|—|
|`study/main/main/IrwE.js`|`IrwE`|Chưa rà|—|—|—|—|
|`study/main/main/Ivi+.js`|`Ivi+`|Chưa rà|—|—|—|—|
|`study/main/main/J5BL.js`|`J5BL`|Chưa rà|—|—|—|—|
|`study/main/main/J78i.js`|`J78i`|Chưa rà|—|—|—|—|
|`study/main/main/J7Az.js`|`J7Az`|Chưa rà|—|—|—|—|
|`study/main/main/JB9/.js`|`JB9/`|Chưa rà|—|—|—|—|
|`study/main/main/JBy8.js`|`JBy8`|Chưa rà|—|—|—|—|
|`study/main/main/JCF/.js`|`JCF/`|Chưa rà|—|—|—|—|
|`study/main/main/JGI1.js`|`JGI1`|Chưa rà|—|—|—|—|
|`study/main/main/JHgL.js`|`JHgL`|Chưa rà|—|—|—|—|
|`study/main/main/JJ3Z.js`|`JJ3Z`|Chưa rà|—|—|—|—|
|`study/main/main/JJ8X.js`|`JJ8X`|Chưa rà|—|—|—|—|
|`study/main/main/JLyq.js`|`JLyq`|Đã đọc đoạn|[internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[4](docs/JS-EVIDENCE.md#media-26)|—|
|`study/main/main/JOqG.js`|`JOqG`|Chưa rà|—|—|—|—|
|`study/main/main/JRAD.js`|`JRAD`|Chưa rà|—|—|—|—|
|`study/main/main/JRK.js`|`/JRK`|Chưa rà|—|—|—|—|
|`study/main/main/JRkD.js`|`JRkD`|Chưa rà|—|—|—|—|
|`study/main/main/JSQU.js`|`JSQU`|Chưa rà|—|—|—|—|
|`study/main/main/JT5d.js`|`JT5d`|Chưa rà|—|—|—|—|
|`study/main/main/JTzB.js`|`JTzB`|Chưa rà|—|—|—|—|
|`study/main/main/JVAD.js`|`JVAD`|Chưa rà|—|—|—|—|
|`study/main/main/JVSJ.js`|`JVSJ`|Chưa rà|—|—|—|—|
|`study/main/main/JVw.js`|`/JVw`|Chưa rà|—|—|—|—|
|`study/main/main/JYJ5.js`|`JYJ5`|Chưa rà|—|—|—|—|
|`study/main/main/Jcck.js`|`Jcck`|Chưa rà|—|—|—|—|
|`study/main/main/Jhe5.js`|`Jhe5`|Chưa rà|—|—|—|—|
|`study/main/main/Jlrq.js`|`Jlrq`|Chưa rà|—|—|—|—|
|`study/main/main/JnaT.js`|`JnaT`|Chưa rà|—|—|—|—|
|`study/main/main/Jp4t.js`|`Jp4t`|Chưa rà|—|—|—|—|
|`study/main/main/Ju6S.js`|`Ju6S`|Chưa rà|—|—|—|—|
|`study/main/main/JvlW.js`|`JvlW`|Chưa rà|—|—|—|—|
|`study/main/main/Jvt4.js`|`Jvt4`|Chưa rà|—|—|—|—|
|`study/main/main/JwZZ.js`|`JwZZ`|Chưa rà|—|—|—|—|
|`study/main/main/Jz/+.js`|`Jz/+`|Chưa rà|—|—|—|—|
|`study/main/main/K+9E.js`|`K+9E`|Chưa rà|—|—|—|—|
|`study/main/main/K/Cq.js`|`K/Cq`|Chưa rà|—|—|—|—|
|`study/main/main/K/tc.js`|`K/tc`|Chưa rà|—|—|—|—|
|`study/main/main/K0Nb.js`|`K0Nb`|Chưa rà|—|—|—|—|
|`study/main/main/K3mO.js`|`K3mO`|Chưa rà|—|—|—|—|
|`study/main/main/K4+H.js`|`K4+H`|Chưa rà|—|—|—|—|
|`study/main/main/K6Wi.js`|`K6Wi`|Chưa rà|—|—|—|—|
|`study/main/main/K6wG.js`|`K6wG`|Chưa rà|—|—|—|—|
|`study/main/main/K7Qs.js`|`K7Qs`|Chưa rà|—|—|—|—|
|`study/main/main/K8Jz.js`|`K8Jz`|Chưa rà|—|—|—|—|
|`study/main/main/K8kB.js`|`K8kB`|Chưa rà|—|—|—|—|
|`study/main/main/KA1r.js`|`KA1r`|Chưa rà|—|—|—|—|
|`study/main/main/KBA3.js`|`KBA3`|Chưa rà|—|—|—|—|
|`study/main/main/KBm5.js`|`KBm5`|Chưa rà|—|—|—|—|
|`study/main/main/KEll.js`|`KEll`|Chưa rà|—|—|—|—|
|`study/main/main/KHTI.js`|`KHTI`|Chưa rà|—|—|—|—|
|`study/main/main/KJ+J.js`|`KJ+J`|Chưa rà|—|—|—|—|
|`study/main/main/KMkd.js`|`KMkd`|Chưa rà|—|—|—|—|
|`study/main/main/KNWu.js`|`KNWu`|Chưa rà|—|—|—|—|
|`study/main/main/KNc0.js`|`KNc0`|Chưa rà|—|—|—|—|
|`study/main/main/KOcn.js`|`KOcn`|Chưa rà|—|—|—|—|
|`study/main/main/KRcn.js`|`KRcn`|Chưa rà|—|—|—|—|
|`study/main/main/KS+g.js`|`KS+g`|Chưa rà|—|—|—|—|
|`study/main/main/KSF8.js`|`KSF8`|Chưa rà|—|—|—|—|
|`study/main/main/KTz0.js`|`KTz0`|Chưa rà|—|—|—|—|
|`study/main/main/KavO.js`|`KavO`|Chưa rà|—|—|—|—|
|`study/main/main/KfNM.js`|`KfNM`|Chưa rà|—|—|—|—|
|`study/main/main/KjYM.js`|`KjYM`|Chưa rà|—|—|—|—|
|`study/main/main/KmYQ.js`|`KmYQ`|Chưa rà|—|—|—|—|
|`study/main/main/Kn1R.js`|`Kn1R`|Đã đọc đoạn|[internal/desktop/message_cards.go](internal/desktop/message_cards.go), [internal/desktop/photo_preview_cache.go](internal/desktop/photo_preview_cache.go), [internal/desktop/image_prefetch.go](internal/desktop/image_prefetch.go) +1|—|[5](docs/JS-EVIDENCE.md#media-21)|—|
|`study/main/main/KoSx.js`|`KoSx`|Chưa rà|—|—|—|—|
|`study/main/main/Kp8n.js`|`Kp8n`|Chưa rà|—|—|—|—|
|`study/main/main/Kqna.js`|`Kqna`|Chưa rà|—|—|—|—|
|`study/main/main/KsVl.js`|`KsVl`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#media-135)|—|
|`study/main/main/Ksa2.js`|`Ksa2`|Chưa rà|—|—|—|—|
|`study/main/main/KvCr.js`|`KvCr`|Chưa rà|—|—|—|—|
|`study/main/main/Kwzu.js`|`Kwzu`|Chưa rà|—|—|—|—|
|`study/main/main/KxtQ.js`|`KxtQ`|Chưa rà|—|—|—|—|
|`study/main/main/Kz5y.js`|`Kz5y`|Chưa rà|—|—|—|—|
|`study/main/main/L7Lv.js`|`L7Lv`|Chưa rà|—|—|—|—|
|`study/main/main/LFvy.js`|`LFvy`|Chưa rà|—|—|—|—|
|`study/main/main/LHQ2.js`|`LHQ2`|Chưa rà|—|—|—|—|
|`study/main/main/LHp5.js`|`LHp5`|Chưa rà|—|—|—|—|
|`study/main/main/LLgs.js`|`LLgs`|Chưa rà|—|—|—|—|
|`study/main/main/LLkn.js`|`LLkn`|Chưa rà|—|—|—|—|
|`study/main/main/LN23.js`|`LN23`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#sync-130)|—|
|`study/main/main/LPlx.js`|`LPlx`|Chưa rà|—|—|—|—|
|`study/main/main/LQ/4.js`|`LQ/4`|Chưa rà|—|—|—|—|
|`study/main/main/LRmi.js`|`LRmi`|Chưa rà|—|—|—|—|
|`study/main/main/LSfJ.js`|`LSfJ`|Chưa rà|—|—|—|—|
|`study/main/main/LUv.js`|`/LUv`|Chưa rà|—|—|—|—|
|`study/main/main/Lc6M.js`|`Lc6M`|Chưa rà|—|—|—|—|
|`study/main/main/Leln.js`|`Leln`|Chưa rà|—|—|—|—|
|`study/main/main/LhK0.js`|`LhK0`|Chưa rà|—|—|—|—|
|`study/main/main/Ljib.js`|`Ljib`|Chưa rà|—|—|—|—|
|`study/main/main/Loxo.js`|`Loxo`|Chưa rà|—|—|—|—|
|`study/main/main/Lrq5.js`|`Lrq5`|Chưa rà|—|—|—|—|
|`study/main/main/LvDl.js`|`LvDl`|Chưa rà|—|—|—|—|
|`study/main/main/M/L8.js`|`m/L8`|Chưa rà|—|—|—|—|
|`study/main/main/M/ni.js`|`M/ni`|Chưa rà|—|—|—|—|
|`study/main/main/M0qH.js`|`M0qH`|Chưa rà|—|—|—|—|
|`study/main/main/M2TY.js`|`M2TY`|Chưa rà|—|—|—|—|
|`study/main/main/M55t.js`|`M55t`|Chưa rà|—|—|—|—|
|`study/main/main/M6yh.js`|`M6yh`|Chưa rà|—|—|—|—|
|`study/main/main/M7og.js`|`M7og`|Chưa rà|—|—|—|—|
|`study/main/main/M9aL.js`|`M9aL`|Chưa rà|—|—|—|—|
|`study/main/main/ME8x.js`|`ME8x`|Chưa rà|—|—|—|—|
|`study/main/main/MERt.js`|`MERt`|Chưa rà|—|—|—|—|
|`study/main/main/MFBU.js`|`MFBU`|Chưa rà|—|—|—|—|
|`study/main/main/MG4E.js`|`MG4E`|Chưa rà|—|—|—|—|
|`study/main/main/MGWK.js`|`MGWK`|Chưa rà|—|—|—|—|
|`study/main/main/MIYt.js`|`MIYt`|Chưa rà|—|—|—|—|
|`study/main/main/ML2M.js`|`ML2M`|Chưa rà|—|—|—|—|
|`study/main/main/MLNk.js`|`MLNk`|Chưa rà|—|—|—|—|
|`study/main/main/MMmD.js`|`MMmD`|Chưa rà|—|—|—|—|
|`study/main/main/MNz0.js`|`MNz0`|Chưa rà|—|—|—|—|
|`study/main/main/MPV0.js`|`MPV0`|Chưa rà|—|—|—|—|
|`study/main/main/MSZs.js`|`MSZs`|Chưa rà|—|—|—|—|
|`study/main/main/MWu7.js`|`MWu7`|Chưa rà|—|—|—|—|
|`study/main/main/MXF5.js`|`MXF5`|Chưa rà|—|—|—|—|
|`study/main/main/Maab.js`|`Maab`|Chưa rà|—|—|—|—|
|`study/main/main/MbQE.js`|`MbQE`|Chưa rà|—|—|—|—|
|`study/main/main/MdMo.js`|`MdMo`|Chưa rà|—|—|—|—|
|`study/main/main/Mgpg.js`|`Mgpg`|Chưa rà|—|—|—|—|
|`study/main/main/MgzW.js`|`MgzW`|Chưa rà|—|—|—|—|
|`study/main/main/Mi3D.js`|`Mi3D`|Chưa rà|—|—|—|—|
|`study/main/main/MlIO.js`|`MlIO`|Chưa rà|—|—|—|—|
|`study/main/main/MmS8.js`|`MmS8`|Chưa rà|—|—|—|—|
|`study/main/main/MrPd.js`|`MrPd`|Chưa rà|—|—|—|—|
|`study/main/main/MyaN.js`|`MyaN`|Chưa rà|—|—|—|—|
|`study/main/main/Mz8P.js`|`Mz8P`|Chưa rà|—|—|—|—|
|`study/main/main/N1xz.js`|`N1xz`|Chưa rà|—|—|—|—|
|`study/main/main/N3/w.js`|`N3/w`|Chưa rà|—|—|—|—|
|`study/main/main/N3bL.js`|`N3bL`|Chưa rà|—|—|—|—|
|`study/main/main/NF1D.js`|`NF1D`|Chưa rà|—|—|—|—|
|`study/main/main/NFKh.js`|`NFKh`|Chưa rà|—|—|—|—|
|`study/main/main/NFXW.js`|`NFXW`|Chưa rà|—|—|—|—|
|`study/main/main/NFjz.js`|`NFjz`|Chưa rà|—|—|—|—|
|`study/main/main/NKxu.js`|`NKxu`|Chưa rà|—|—|—|—|
|`study/main/main/NLsH.js`|`NLsH`|Chưa rà|—|—|—|—|
|`study/main/main/NOtv.js`|`NOtv`|Chưa rà|—|—|—|—|
|`study/main/main/NPLm.js`|`NPLm`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/NPVW.js`|`NPVW`|Đã đọc đoạn|[internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[2](docs/JS-EVIDENCE.md#desktop-79)|—|
|`study/main/main/NStS.js`|`NStS`|Chưa rà|—|—|—|—|
|`study/main/main/NTiX.js`|`NTiX`|Chưa rà|—|—|—|—|
|`study/main/main/NcB8.js`|`NcB8`|Chưa rà|—|—|—|—|
|`study/main/main/Negr.js`|`Negr`|Chưa rà|—|—|—|—|
|`study/main/main/Ng9f.js`|`Ng9f`|Chưa rà|—|—|—|—|
|`study/main/main/NgjO.js`|`NgjO`|Chưa rà|—|—|—|—|
|`study/main/main/Ngr4.js`|`Ngr4`|Chưa rà|—|—|—|—|
|`study/main/main/NjZq.js`|`NjZq`|Chưa rà|—|—|—|—|
|`study/main/main/Njqi.js`|`Njqi`|Chưa rà|—|—|—|—|
|`study/main/main/Nk1h.js`|`Nk1h`|Chưa rà|—|—|—|—|
|`study/main/main/NkYg.js`|`NkYg`|Chưa rà|—|—|—|—|
|`study/main/main/Npjl.js`|`Npjl`|Chưa rà|—|—|—|—|
|`study/main/main/Ns3O.js`|`Ns3O`|Chưa rà|—|—|—|—|
|`study/main/main/NykK.js`|`NykK`|Chưa rà|—|—|—|—|
|`study/main/main/O+tg.js`|`O+tg`|Chưa rà|—|—|—|—|
|`study/main/main/O0oS.js`|`O0oS`|Chưa rà|—|—|—|—|
|`study/main/main/O0oV.js`|`O0oV`|Chưa rà|—|—|—|—|
|`study/main/main/O2Of.js`|`O2Of`|Chưa rà|—|—|—|—|
|`study/main/main/O2re.js`|`O2re`|Chưa rà|—|—|—|—|
|`study/main/main/O7/Y.js`|`O7/Y`|Chưa rà|—|—|—|—|
|`study/main/main/O7dg.js`|`O7dg`|Chưa rà|—|—|—|—|
|`study/main/main/OBzi.js`|`OBzi`|Chưa rà|—|—|—|—|
|`study/main/main/OCs9.js`|`OCs9`|Chưa rà|—|—|—|—|
|`study/main/main/OGfk.js`|`OGfk`|Chưa rà|—|—|—|—|
|`study/main/main/OGgg.js`|`OGgg`|Chưa rà|—|—|—|—|
|`study/main/main/OIYi.js`|`OIYi`|Chưa rà|—|—|—|—|
|`study/main/main/OKQc.js`|`OKQc`|Rỗng|—|—|—|—|
|`study/main/main/OLOl.js`|`OLOl`|Chưa rà|—|—|—|—|
|`study/main/main/OLod.js`|`OLod`|Chưa rà|—|—|—|—|
|`study/main/main/OO8C.js`|`OO8C`|Chưa rà|—|—|—|—|
|`study/main/main/OQP.js`|`/OQP`|Chưa rà|—|—|—|—|
|`study/main/main/OTfX.js`|`OTfX`|Chưa rà|—|—|—|—|
|`study/main/main/Oaa7.js`|`Oaa7`|Chưa rà|—|—|—|—|
|`study/main/main/Ob0Z.js`|`Ob0Z`|Chưa rà|—|—|—|—|
|`study/main/main/Ocsb.js`|`Ocsb`|Chưa rà|—|—|—|—|
|`study/main/main/Of+w.js`|`Of+w`|Chưa rà|—|—|—|—|
|`study/main/main/OfGl.js`|`OfGl`|Chưa rà|—|—|—|—|
|`study/main/main/OfK0.js`|`OfK0`|Chưa rà|—|—|—|—|
|`study/main/main/OjkT.js`|`OjkT`|Chưa rà|—|—|—|—|
|`study/main/main/OlEr.js`|`OlEr`|Chưa rà|—|—|—|—|
|`study/main/main/OmwH.js`|`OmwH`|Chưa rà|—|—|—|—|
|`study/main/main/OnFH.js`|`OnFH`|Chưa rà|—|—|—|—|
|`study/main/main/Onz0.js`|`Onz0`|Chưa rà|—|—|—|—|
|`study/main/main/OoRJ.js`|`OoRJ`|Chưa rà|—|—|—|—|
|`study/main/main/OreS.js`|`OreS`|Chưa rà|—|—|—|—|
|`study/main/main/Oxv6.js`|`Oxv6`|Chưa rà|—|—|—|—|
|`study/main/main/P+34.js`|`P+34`|Chưa rà|—|—|—|—|
|`study/main/main/P/J0.js`|`P/J0`|Chưa rà|—|—|—|—|
|`study/main/main/P/rL.js`|`p/rL`|Chưa rà|—|—|—|—|
|`study/main/main/P5OD.js`|`P5OD`|Chưa rà|—|—|—|—|
|`study/main/main/P7XM.js`|`P7XM`|Chưa rà|—|—|—|—|
|`study/main/main/PA2r.js`|`PA2r`|Chưa rà|—|—|—|—|
|`study/main/main/PBHk.js`|`PBHk`|Chưa rà|—|—|—|—|
|`study/main/main/PDOQ.js`|`PDOQ`|Chưa rà|—|—|—|—|
|`study/main/main/PDX0.js`|`PDX0`|Chưa rà|—|—|—|—|
|`study/main/main/PENp.js`|`PENp`|Chưa rà|—|—|—|—|
|`study/main/main/PFyZ.js`|`PFyZ`|Chưa rà|—|—|—|—|
|`study/main/main/PGkK.js`|`PGkK`|Chưa rà|—|—|—|—|
|`study/main/main/PGvV.js`|`PGvV`|Chưa rà|—|—|—|—|
|`study/main/main/PJMN.js`|`PJMN`|Chưa rà|—|—|—|—|
|`study/main/main/PJlo.js`|`PJlo`|Chưa rà|—|—|—|—|
|`study/main/main/PJuT.js`|`PJuT`|Chưa rà|—|—|—|—|
|`study/main/main/PLj1.js`|`PLj1`|Chưa rà|—|—|—|—|
|`study/main/main/PObO.js`|`PObO`|Chưa rà|—|—|—|—|
|`study/main/main/PQ6H.js`|`PQ6H`|Chưa rà|—|—|—|—|
|`study/main/main/PQA1.js`|`PQA1`|Chưa rà|—|—|—|—|
|`study/main/main/PQr4.js`|`PQr4`|Chưa rà|—|—|—|—|
|`study/main/main/PVpz.js`|`PVpz`|Chưa rà|—|—|—|—|
|`study/main/main/PXiR.js`|`PXiR`|Chưa rà|—|—|—|—|
|`study/main/main/PaKp.js`|`PaKp`|Chưa rà|—|—|—|—|
|`study/main/main/PdSl.js`|`PdSl`|Chưa rà|—|—|—|—|
|`study/main/main/Pe6h.js`|`Pe6h`|Chưa rà|—|—|—|—|
|`study/main/main/PeUW.js`|`PeUW`|Chưa rà|—|—|—|—|
|`study/main/main/PhBv.js`|`PhBv`|Chưa rà|—|—|—|—|
|`study/main/main/PmM3.js`|`PmM3`|Chưa rà|—|—|—|—|
|`study/main/main/PmZf.js`|`PmZf`|Chưa rà|—|—|—|—|
|`study/main/main/PpIw.js`|`PpIw`|Chưa rà|—|—|—|—|
|`study/main/main/Puk3.js`|`Puk3`|Chưa rà|—|—|—|—|
|`study/main/main/PvD+.js`|`PvD+`|Chưa rà|—|—|—|—|
|`study/main/main/Q+44.js`|`Q+44`|Chưa rà|—|—|—|—|
|`study/main/main/Q+z3.js`|`Q+z3`|Chưa rà|—|—|—|—|
|`study/main/main/Q3fx.js`|`Q3fx`|Chưa rà|—|—|—|—|
|`study/main/main/Q6LI.js`|`Q6LI`|Chưa rà|—|—|—|—|
|`study/main/main/Q7+W.js`|`Q7+W`|Chưa rà|—|—|—|—|
|`study/main/main/Q9w+.js`|`Q9w+`|Chưa rà|—|—|—|—|
|`study/main/main/QB2e.js`|`QB2e`|Chưa rà|—|—|—|—|
|`study/main/main/QILm.js`|`QILm`|Chưa rà|—|—|—|—|
|`study/main/main/QS11.js`|`QS11`|Chưa rà|—|—|—|—|
|`study/main/main/QWwp.js`|`QWwp`|Chưa rà|—|—|—|—|
|`study/main/main/QX98.js`|`QX98`|Chưa rà|—|—|—|—|
|`study/main/main/QY2W.js`|`QY2W`|Chưa rà|—|—|—|—|
|`study/main/main/QduZ.js`|`QduZ`|Chưa rà|—|—|—|—|
|`study/main/main/Qj4J.js`|`Qj4J`|Chưa rà|—|—|—|—|
|`study/main/main/QkVE.js`|`QkVE`|Chưa rà|—|—|—|—|
|`study/main/main/Qo9l.js`|`Qo9l`|Chưa rà|—|—|—|—|
|`study/main/main/Qpln.js`|`Qpln`|Chưa rà|—|—|—|—|
|`study/main/main/QqLw.js`|`QqLw`|Chưa rà|—|—|—|—|
|`study/main/main/Qs2e.js`|`Qs2e`|Chưa rà|—|—|—|—|
|`study/main/main/Qs3B.js`|`Qs3B`|Chưa rà|—|—|—|—|
|`study/main/main/Qs9i.js`|`Qs9i`|Chưa rà|—|—|—|—|
|`study/main/main/Qswa.js`|`Qswa`|Chưa rà|—|—|—|—|
|`study/main/main/Qu/n.js`|`Qu/n`|Chưa rà|—|—|—|—|
|`study/main/main/QuJL.js`|`QuJL`|Chưa rà|—|—|—|—|
|`study/main/main/QxEN.js`|`QxEN`|Chưa rà|—|—|—|—|
|`study/main/main/Qzzd.js`|`Qzzd`|Chưa rà|—|—|—|—|
|`study/main/main/R2CK.js`|`R2CK`|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go), [internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go)|—|[2](docs/JS-EVIDENCE.md#sync-132)|—|
|`study/main/main/RAbO.js`|`RAbO`|Chưa rà|—|—|—|—|
|`study/main/main/RAwQ.js`|`RAwQ`|Chưa rà|—|—|—|—|
|`study/main/main/RF7s.js`|`RF7s`|Chưa rà|—|—|—|—|
|`study/main/main/RHep.js`|`RHep`|Chưa rà|—|—|—|—|
|`study/main/main/RI6O.js`|`RI6O`|Chưa rà|—|—|—|—|
|`study/main/main/RK3t.js`|`RK3t`|Chưa rà|—|—|—|—|
|`study/main/main/RN61.js`|`RN61`|Chưa rà|—|—|—|—|
|`study/main/main/RSjF.js`|`RSjF`|Chưa rà|—|—|—|—|
|`study/main/main/RSpE.js`|`RSpE`|Chưa rà|—|—|—|—|
|`study/main/main/RUFQ.js`|`RUFQ`|Chưa rà|—|—|—|—|
|`study/main/main/RYgg.js`|`RYgg`|Chưa rà|—|—|—|—|
|`study/main/main/RZWB.js`|`RZWB`|Chưa rà|—|—|—|—|
|`study/main/main/RfpG.js`|`RfpG`|Chưa rà|—|—|—|—|
|`study/main/main/Rlqv.js`|`Rlqv`|Chưa rà|—|—|—|—|
|`study/main/main/RnBS.js`|`RnBS`|Chưa rà|—|—|—|—|
|`study/main/main/RnhZ.js`|`RnhZ`|Chưa rà|—|—|—|—|
|`study/main/main/RoFp.js`|`RoFp`|Chưa rà|—|—|—|—|
|`study/main/main/Rw5y.js`|`Rw5y`|Chưa rà|—|—|—|—|
|`study/main/main/RxAc.js`|`RxAc`|Chưa rà|—|—|—|—|
|`study/main/main/Ryh/.js`|`Ryh/`|Chưa rà|—|—|—|—|
|`study/main/main/S5Wl.js`|`S5Wl`|Chưa rà|—|—|—|—|
|`study/main/main/S6kV.js`|`S6kV`|Chưa rà|—|—|—|—|
|`study/main/main/S6ln.js`|`S6ln`|Chưa rà|—|—|—|—|
|`study/main/main/SCdA.js`|`SCdA`|Chưa rà|—|—|—|—|
|`study/main/main/SDw0.js`|`SDw0`|Chưa rà|—|—|—|—|
|`study/main/main/SFxW.js`|`SFxW`|Chưa rà|—|—|—|—|
|`study/main/main/SGjP.js`|`SGjP`|Chưa rà|—|—|—|—|
|`study/main/main/SIxC.js`|`SIxC`|Chưa rà|—|—|—|—|
|`study/main/main/SLRW.js`|`SLRW`|Chưa rà|—|—|—|—|
|`study/main/main/SMVp.js`|`SMVp`|Chưa rà|—|—|—|—|
|`study/main/main/SX61.js`|`SX61`|Chưa rà|—|—|—|—|
|`study/main/main/SYHD.js`|`SYHD`|Chưa rà|—|—|—|—|
|`study/main/main/SatO.js`|`SatO`|Chưa rà|—|—|—|—|
|`study/main/main/SfDO.js`|`SfDO`|Chưa rà|—|—|—|—|
|`study/main/main/SfRM.js`|`SfRM`|Chưa rà|—|—|—|—|
|`study/main/main/SnjC.js`|`SnjC`|Chưa rà|—|—|—|—|
|`study/main/main/Stgp.js`|`Stgp`|Chưa rà|—|—|—|—|
|`study/main/main/T+bx.js`|`T+bx`|Chưa rà|—|—|—|—|
|`study/main/main/T0aS.js`|`T0aS`|Chưa rà|—|—|—|—|
|`study/main/main/T6G6.js`|`T6G6`|Chưa rà|—|—|—|—|
|`study/main/main/T7kW.js`|`T7kW`|Chưa rà|—|—|—|—|
|`study/main/main/TCI8.js`|`TCI8`|Chưa rà|—|—|—|—|
|`study/main/main/TCJ/.js`|`TCJ/`|Chưa rà|—|—|—|—|
|`study/main/main/TF3C.js`|`TF3C`|Chưa rà|—|—|—|—|
|`study/main/main/THES.js`|`THES`|Chưa rà|—|—|—|—|
|`study/main/main/THEV.js`|`THEV`|Chưa rà|—|—|—|—|
|`study/main/main/TMBm.js`|`TMBm`|Chưa rà|—|—|—|—|
|`study/main/main/TMLr.js`|`TMLr`|Chưa rà|—|—|—|—|
|`study/main/main/TMdL.js`|`TMdL`|Chưa rà|—|—|—|—|
|`study/main/main/TNMF.js`|`TNMF`|Chưa rà|—|—|—|—|
|`study/main/main/TWQb.js`|`TWQb`|Chưa rà|—|—|—|—|
|`study/main/main/TdXX.js`|`TdXX`|Chưa rà|—|—|—|—|
|`study/main/main/ThTW.js`|`ThTW`|Chưa rà|—|—|—|—|
|`study/main/main/TlYt.js`|`TlYt`|Chưa rà|—|—|—|—|
|`study/main/main/To31.js`|`To31`|Chưa rà|—|—|—|—|
|`study/main/main/Tp0g.js`|`Tp0g`|Chưa rà|—|—|—|—|
|`study/main/main/Tr6L.js`|`Tr6L`|Chưa rà|—|—|—|—|
|`study/main/main/TuBq.js`|`TuBq`|Chưa rà|—|—|—|—|
|`study/main/main/TulE.js`|`TulE`|Chưa rà|—|—|—|—|
|`study/main/main/TvSv.js`|`TvSv`|Chưa rà|—|—|—|—|
|`study/main/main/U/wY.js`|`U/wY`|Chưa rà|—|—|—|—|
|`study/main/main/U6jy.js`|`U6jy`|Chưa rà|—|—|—|—|
|`study/main/main/U8FG.js`|`U8FG`|Chưa rà|—|—|—|—|
|`study/main/main/U9cI.js`|`U9cI`|Chưa rà|—|—|—|—|
|`study/main/main/UCR5.js`|`UCR5`|Chưa rà|—|—|—|—|
|`study/main/main/UDhR.js`|`UDhR`|Chưa rà|—|—|—|—|
|`study/main/main/UIXT.js`|`UIXT`|Chưa rà|—|—|—|—|
|`study/main/main/UJDs.js`|`UJDs`|Chưa rà|—|—|—|—|
|`study/main/main/UK4g.js`|`UK4g`|Chưa rà|—|—|—|—|
|`study/main/main/UMSQ.js`|`UMSQ`|Chưa rà|—|—|—|—|
|`study/main/main/UNVE.js`|`UNVE`|Chưa rà|—|—|—|—|
|`study/main/main/UO+e.js`|`UO+e`|Chưa rà|—|—|—|—|
|`study/main/main/UQ3f.js`|`UQ3f`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/USCx.js`|`USCx`|Chưa rà|—|—|—|—|
|`study/main/main/UTVS.js`|`UTVS`|Chưa rà|—|—|—|—|
|`study/main/main/UURK.js`|`UURK`|Chưa rà|—|—|—|—|
|`study/main/main/UXua.js`|`UXua`|Chưa rà|—|—|—|—|
|`study/main/main/Uc0j.js`|`Uc0j`|Chưa rà|—|—|—|—|
|`study/main/main/Uelk.js`|`Uelk`|Chưa rà|—|—|—|—|
|`study/main/main/UfRf.js`|`UfRf`|Chưa rà|—|—|—|—|
|`study/main/main/Uhae.js`|`Uhae`|Chưa rà|—|—|—|—|
|`study/main/main/UiaE.js`|`UiaE`|Chưa rà|—|—|—|—|
|`study/main/main/Ujx3.js`|`Ujx3`|Chưa rà|—|—|—|—|
|`study/main/main/UnF2.js`|`UnF2`|Chưa rà|—|—|—|—|
|`study/main/main/UpQW.js`|`UpQW`|Chưa rà|—|—|—|—|
|`study/main/main/Ur1D.js`|`Ur1D`|Chưa rà|—|—|—|—|
|`study/main/main/Us5w.js`|`Us5w`|Chưa rà|—|—|—|—|
|`study/main/main/UthW.js`|`UthW`|Chưa rà|—|—|—|—|
|`study/main/main/Uv7S.js`|`Uv7S`|Chưa rà|—|—|—|—|
|`study/main/main/Uzj0.js`|`Uzj0`|Chưa rà|—|—|—|—|
|`study/main/main/V/9d.js`|`V/9d`|Chưa rà|—|—|—|—|
|`study/main/main/V/gh.js`|`V/gh`|Chưa rà|—|—|—|—|
|`study/main/main/V/rv.js`|`v/rv`|Chưa rà|—|—|—|—|
|`study/main/main/V1e.js`|`/V1e`|Chưa rà|—|—|—|—|
|`study/main/main/V2x9.js`|`V2x9`|Chưa rà|—|—|—|—|
|`study/main/main/V46n.js`|`V46n`|Chưa rà|—|—|—|—|
|`study/main/main/V6Ve.js`|`V6Ve`|Chưa rà|—|—|—|—|
|`study/main/main/V8xY.js`|`V8xY`|Chưa rà|—|—|—|—|
|`study/main/main/V9sK.js`|`V9sK`|Chưa rà|—|—|—|—|
|`study/main/main/VJTW.js`|`VJTW`|Chưa rà|—|—|—|—|
|`study/main/main/VQZP.js`|`VQZP`|Chưa rà|—|—|—|—|
|`study/main/main/VSNY.js`|`VSNY`|Chưa rà|—|—|—|—|
|`study/main/main/VSQm.js`|`VSQm`|Chưa rà|—|—|—|—|
|`study/main/main/VShk.js`|`VShk`|Chưa rà|—|—|—|—|
|`study/main/main/VTBJ.js`|`VTBJ`|Chưa rà|—|—|—|—|
|`study/main/main/VVt6.js`|`VVt6`|Chưa rà|—|—|—|—|
|`study/main/main/VYFn.js`|`VYFn`|Chưa rà|—|—|—|—|
|`study/main/main/VZhY.js`|`VZhY`|Chưa rà|—|—|—|—|
|`study/main/main/VZvq.js`|`VZvq`|Chưa rà|—|—|—|—|
|`study/main/main/Vclq.js`|`Vclq`|Chưa rà|—|—|—|—|
|`study/main/main/Vmt4.js`|`Vmt4`|Chưa rà|—|—|—|—|
|`study/main/main/VmuJ.js`|`VmuJ`|Chưa rà|—|—|—|—|
|`study/main/main/VpIT.js`|`VpIT`|Chưa rà|—|—|—|—|
|`study/main/main/VsLK.js`|`VsLK`|Chưa rà|—|—|—|—|
|`study/main/main/Vsvh.js`|`Vsvh`|Chưa rà|—|—|—|—|
|`study/main/main/VtPO.js`|`VtPO`|Chưa rà|—|—|—|—|
|`study/main/main/Vu81.js`|`Vu81`|Chưa rà|—|—|—|—|
|`study/main/main/VvWY.js`|`VvWY`|Chưa rà|—|—|—|—|
|`study/main/main/VxEN.js`|`VxEN`|Chưa rà|—|—|—|—|
|`study/main/main/Vxli.js`|`Vxli`|Chưa rà|—|—|—|—|
|`study/main/main/Vywy.js`|`Vywy`|Chưa rà|—|—|—|—|
|`study/main/main/W+DE.js`|`W+DE`|Chưa rà|—|—|—|—|
|`study/main/main/W3fk.js`|`W3fk`|Chưa rà|—|—|—|—|
|`study/main/main/W3re.js`|`W3re`|Chưa rà|—|—|—|—|
|`study/main/main/W8fB.js`|`W8fB`|Chưa rà|—|—|—|—|
|`study/main/main/WD9W.js`|`WD9W`|Chưa rà|—|—|—|—|
|`study/main/main/WFT1.js`|`WFT1`|Chưa rà|—|—|—|—|
|`study/main/main/WFqU.js`|`WFqU`|Chưa rà|—|—|—|—|
|`study/main/main/WGcu.js`|`WGcu`|Chưa rà|—|—|—|—|
|`study/main/main/WHLT.js`|`WHLT`|Chưa rà|—|—|—|—|
|`study/main/main/WHjd.js`|`WHjd`|Chưa rà|—|—|—|—|
|`study/main/main/WKFt.js`|`WKFt`|Chưa rà|—|—|—|—|
|`study/main/main/WPNs.js`|`WPNs`|Chưa rà|—|—|—|—|
|`study/main/main/WQ9x.js`|`WQ9x`|Chưa rà|—|—|—|—|
|`study/main/main/WSI5.js`|`WSI5`|Chưa rà|—|—|—|—|
|`study/main/main/WUfm.js`|`WUfm`|Chưa rà|—|—|—|—|
|`study/main/main/WUlk.js`|`WUlk`|Chưa rà|—|—|—|—|
|`study/main/main/WV3.js`|`/WV3`|Chưa rà|—|—|—|—|
|`study/main/main/WVan.js`|`WVan`|Chưa rà|—|—|—|—|
|`study/main/main/WYAk.js`|`WYAk`|Chưa rà|—|—|—|—|
|`study/main/main/WYrj.js`|`WYrj`|Chưa rà|—|—|—|—|
|`study/main/main/Wc52.js`|`Wc52`|Chưa rà|—|—|—|—|
|`study/main/main/WetM.js`|`WetM`|Chưa rà|—|—|—|—|
|`study/main/main/Wf4.js`|`/Wf4`|Chưa rà|—|—|—|—|
|`study/main/main/WiCt.js`|`WiCt`|Chưa rà|—|—|—|—|
|`study/main/main/Wjhb.js`|`Wjhb`|Rỗng|—|—|—|—|
|`study/main/main/WkXI.js`|`WkXI`|Chưa rà|—|—|—|—|
|`study/main/main/WlON.js`|`WlON`|Chưa rà|—|—|—|—|
|`study/main/main/WlaI.js`|`WlaI`|Chưa rà|—|—|—|—|
|`study/main/main/Wn1/.js`|`Wn1/`|Chưa rà|—|—|—|—|
|`study/main/main/Wnn1.js`|`Wnn1`|Chưa rà|—|—|—|—|
|`study/main/main/WosZ.js`|`WosZ`|Chưa rà|—|—|—|—|
|`study/main/main/Wsuc.js`|`Wsuc`|Chưa rà|—|—|—|—|
|`study/main/main/Wv91.js`|`Wv91`|Chưa rà|—|—|—|—|
|`study/main/main/WvpN.js`|`WvpN`|Chưa rà|—|—|—|—|
|`study/main/main/WxRl.js`|`WxRl`|Chưa rà|—|—|—|—|
|`study/main/main/WyCu.js`|`WyCu`|Chưa rà|—|—|—|—|
|`study/main/main/Wypo.js`|`Wypo`|Chưa rà|—|—|—|—|
|`study/main/main/X31w.js`|`X31w`|Chưa rà|—|—|—|—|
|`study/main/main/X34b.js`|`X34b`|Chưa rà|—|—|—|—|
|`study/main/main/X5v.js`|`/X5v`|Chưa rà|—|—|—|—|
|`study/main/main/X709.js`|`X709`|Chưa rà|—|—|—|—|
|`study/main/main/XB6V.js`|`XB6V`|Chưa rà|—|—|—|—|
|`study/main/main/XD9Q.js`|`XD9Q`|Chưa rà|—|—|—|—|
|`study/main/main/XDOQ.js`|`XDOQ`|Đã đọc đoạn|[internal/desktop/events.go](internal/desktop/events.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go)|—|[1](docs/JS-EVIDENCE.md#desktop-85)|—|
|`study/main/main/XDpg.js`|`XDpg`|Chưa rà|—|—|—|—|
|`study/main/main/XDu3.js`|`XDu3`|Chưa rà|—|—|—|—|
|`study/main/main/XG9t.js`|`XG9t`|Chưa rà|—|—|—|—|
|`study/main/main/XGwC.js`|`XGwC`|Chưa rà|—|—|—|—|
|`study/main/main/XJ/a.js`|`XJ/a`|Chưa rà|—|—|—|—|
|`study/main/main/XKXC.js`|`XKXC`|Chưa rà|—|—|—|—|
|`study/main/main/XLvN.js`|`XLvN`|Chưa rà|—|—|—|—|
|`study/main/main/XMvv.js`|`XMvv`|Chưa rà|—|—|—|—|
|`study/main/main/XP29.js`|`XP29`|Chưa rà|—|—|—|—|
|`study/main/main/XPAe.js`|`XPAe`|Chưa rà|—|—|—|—|
|`study/main/main/XQrA.js`|`XQrA`|Chưa rà|—|—|—|—|
|`study/main/main/XSSL.js`|`XSSL`|Chưa rà|—|—|—|—|
|`study/main/main/XUC.js`|`/XUC`|Chưa rà|—|—|—|—|
|`study/main/main/XVBg.js`|`XVBg`|Chưa rà|—|—|—|—|
|`study/main/main/XaGS.js`|`XaGS`|Chưa rà|—|—|—|—|
|`study/main/main/XdWb.js`|`XdWb`|Chưa rà|—|—|—|—|
|`study/main/main/Xhqo.js`|`Xhqo`|Chưa rà|—|—|—|—|
|`study/main/main/Xi7e.js`|`Xi7e`|Chưa rà|—|—|—|—|
|`study/main/main/Xk0L.js`|`Xk0L`|Chưa rà|—|—|—|—|
|`study/main/main/Xkum.js`|`Xkum`|Chưa rà|—|—|—|—|
|`study/main/main/XnP8.js`|`XnP8`|Chưa rà|—|—|—|—|
|`study/main/main/XuBa.js`|`XuBa`|Chưa rà|—|—|—|—|
|`study/main/main/XvhB.js`|`XvhB`|Chưa rà|—|—|—|—|
|`study/main/main/Y+1P.js`|`Y+1P`|Chưa rà|—|—|—|—|
|`study/main/main/Y2Yi.js`|`Y2Yi`|Chưa rà|—|—|—|—|
|`study/main/main/Y2h9.js`|`Y2h9`|Chưa rà|—|—|—|—|
|`study/main/main/Y41u.js`|`Y41u`|Chưa rà|—|—|—|—|
|`study/main/main/Y58e.js`|`Y58e`|Chưa rà|—|—|—|—|
|`study/main/main/Y65e.js`|`Y65e`|Chưa rà|—|—|—|—|
|`study/main/main/Y6nd.js`|`Y6nd`|Chưa rà|—|—|—|—|
|`study/main/main/YBdB.js`|`YBdB`|Chưa rà|—|—|—|—|
|`study/main/main/YESw.js`|`YESw`|Chưa rà|—|—|—|—|
|`study/main/main/YEoC.js`|`YEoC`|Chưa rà|—|—|—|—|
|`study/main/main/YL8B.js`|`YL8B`|Chưa rà|—|—|—|—|
|`study/main/main/YLEV.js`|`YLEV`|Chưa rà|—|—|—|—|
|`study/main/main/YNIk.js`|`YNIk`|Chưa rà|—|—|—|—|
|`study/main/main/YRex.js`|`YRex`|Chưa rà|—|—|—|—|
|`study/main/main/YSYp.js`|`YSYp`|Chưa rà|—|—|—|—|
|`study/main/main/YTAV.js`|`YTAV`|Chưa rà|—|—|—|—|
|`study/main/main/YZMJ.js`|`YZMJ`|Chưa rà|—|—|—|—|
|`study/main/main/YZti.js`|`YZti`|Chưa rà|—|—|—|—|
|`study/main/main/YeLo.js`|`YeLo`|Chưa rà|—|—|—|—|
|`study/main/main/YinS.js`|`YinS`|Chưa rà|—|—|—|—|
|`study/main/main/Yl80.js`|`Yl80`|Chưa rà|—|—|—|—|
|`study/main/main/Ym2y.js`|`Ym2y`|Chưa rà|—|—|—|—|
|`study/main/main/YqD2.js`|`YqD2`|Chưa rà|—|—|—|—|
|`study/main/main/YrRS.js`|`YrRS`|Chưa rà|—|—|—|—|
|`study/main/main/YuTi.js`|`YuTi`|Chưa rà|—|—|—|—|
|`study/main/main/Z+6F.js`|`Z+6F`|Chưa rà|—|—|—|—|
|`study/main/main/Z0GY.js`|`Z0GY`|Rỗng|—|—|—|—|
|`study/main/main/Z0cm.js`|`Z0cm`|Chưa rà|—|—|—|—|
|`study/main/main/Z1yI.js`|`Z1yI`|Chưa rà|—|—|—|—|
|`study/main/main/Z3Ei.js`|`Z3Ei`|Chưa rà|—|—|—|—|
|`study/main/main/Z4QM.js`|`Z4QM`|Chưa rà|—|—|—|—|
|`study/main/main/Z7YX.js`|`Z7YX`|Chưa rà|—|—|—|—|
|`study/main/main/Z8gs.js`|`Z8gs`|Chưa rà|—|—|—|—|
|`study/main/main/Z8oC.js`|`Z8oC`|Chưa rà|—|—|—|—|
|`study/main/main/Z9lY.js`|`Z9lY`|Chưa rà|—|—|—|—|
|`study/main/main/ZAMP.js`|`ZAMP`|Chưa rà|—|—|—|—|
|`study/main/main/ZBh2.js`|`ZBh2`|Chưa rà|—|—|—|—|
|`study/main/main/ZC5O.js`|`ZC5O`|Chưa rà|—|—|—|—|
|`study/main/main/ZFWI.js`|`ZFWI`|Chưa rà|—|—|—|—|
|`study/main/main/ZG3m.js`|`ZG3m`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#sync-137)|—|
|`study/main/main/ZJO7.js`|`ZJO7`|Chưa rà|—|—|—|—|
|`study/main/main/ZLCw.js`|`ZLCw`|Chưa rà|—|—|—|—|
|`study/main/main/ZQXI.js`|`ZQXI`|Chưa rà|—|—|—|—|
|`study/main/main/ZQzv.js`|`ZQzv`|Đã đọc đoạn|[internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go), [internal/desktop/desktop.go](internal/desktop/desktop.go)|—|[2](docs/JS-EVIDENCE.md#desktop-86)|—|
|`study/main/main/ZR4k.js`|`ZR4k`|Chưa rà|—|—|—|—|
|`study/main/main/ZS7o.js`|`ZS7o`|Chưa rà|—|—|—|—|
|`study/main/main/ZTxy.js`|`ZTxy`|Chưa rà|—|—|—|—|
|`study/main/main/ZU8H.js`|`ZU8H`|Chưa rà|—|—|—|—|
|`study/main/main/ZUCT.js`|`ZUCT`|Chưa rà|—|—|—|—|
|`study/main/main/ZWtO.js`|`ZWtO`|Chưa rà|—|—|—|—|
|`study/main/main/ZZFE.js`|`ZZFE`|Chưa rà|—|—|—|—|
|`study/main/main/Zd59.js`|`Zd59`|Chưa rà|—|—|—|—|
|`study/main/main/Zduo.js`|`Zduo`|Chưa rà|—|—|—|—|
|`study/main/main/ZlRU.js`|`ZlRU`|Chưa rà|—|—|—|—|
|`study/main/main/Zm6R.js`|`Zm6R`|Chưa rà|—|—|—|—|
|`study/main/main/ZmdH.js`|`ZmdH`|Chưa rà|—|—|—|—|
|`study/main/main/a7gF.js`|`a7gF`|Chưa rà|—|—|—|—|
|`study/main/main/a8aq.js`|`a8aq`|Chưa rà|—|—|—|—|
|`study/main/main/a9ph.js`|`a9ph`|Chưa rà|—|—|—|—|
|`study/main/main/aBYf.js`|`aBYf`|Chưa rà|—|—|—|—|
|`study/main/main/aDNc.js`|`aDNc`|Chưa rà|—|—|—|—|
|`study/main/main/aGTv.js`|`aGTv`|Chưa rà|—|—|—|—|
|`study/main/main/aIdf.js`|`aIdf`|Chưa rà|—|—|—|—|
|`study/main/main/aIsn.js`|`aIsn`|Chưa rà|—|—|—|—|
|`study/main/main/aLZP.js`|`aLZP`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/aMN+.js`|`aMN+`|Chưa rà|—|—|—|—|
|`study/main/main/aNJV.js`|`aNJV`|Chưa rà|—|—|—|—|
|`study/main/main/aNko.js`|`aNko`|Chưa rà|—|—|—|—|
|`study/main/main/aOH.js`|`/aOH`|Chưa rà|—|—|—|—|
|`study/main/main/aQkU.js`|`aQkU`|Chưa rà|—|—|—|—|
|`study/main/main/aTK+.js`|`aTK+`|Chưa rà|—|—|—|—|
|`study/main/main/aUQ.js`|`/aUQ`|Chưa rà|—|—|—|—|
|`study/main/main/aUsF.js`|`aUsF`|Chưa rà|—|—|—|—|
|`study/main/main/aYk2.js`|`aYk2`|Chưa rà|—|—|—|—|
|`study/main/main/aZpx.js`|`aZpx`|Chưa rà|—|—|—|—|
|`study/main/main/abIc.js`|`abIc`|Chưa rà|—|—|—|—|
|`study/main/main/ac9z.js`|`ac9z`|Chưa rà|—|—|—|—|
|`study/main/main/adU4.js`|`adU4`|Chưa rà|—|—|—|—|
|`study/main/main/ae89.js`|`ae89`|Chưa rà|—|—|—|—|
|`study/main/main/afO8.js`|`afO8`|Chưa rà|—|—|—|—|
|`study/main/main/ahcC.js`|`ahcC`|Chưa rà|—|—|—|—|
|`study/main/main/ai/C.js`|`ai/C`|Chưa rà|—|—|—|—|
|`study/main/main/ajHx.js`|`ajHx`|Chưa rà|—|—|—|—|
|`study/main/main/al0A.js`|`al0A`|Rỗng|—|—|—|—|
|`study/main/main/amaH.js`|`amaH`|Chưa rà|—|—|—|—|
|`study/main/main/ascj.js`|`ascj`|Chưa rà|—|—|—|—|
|`study/main/main/at4Q.js`|`at4Q`|Chưa rà|—|—|—|—|
|`study/main/main/az/N.js`|`az/N`|Chưa rà|—|—|—|—|
|`study/main/main/b12v.js`|`b12v`|Chưa rà|—|—|—|—|
|`study/main/main/b1Dy.js`|`b1Dy`|Chưa rà|—|—|—|—|
|`study/main/main/b1it.js`|`b1it`|Chưa rà|—|—|—|—|
|`study/main/main/b3Jv.js`|`b3Jv`|Chưa rà|—|—|—|—|
|`study/main/main/b6zn.js`|`b6zn`|Chưa rà|—|—|—|—|
|`study/main/main/bAum.js`|`bAum`|Chưa rà|—|—|—|—|
|`study/main/main/bBLl.js`|`bBLl`|Chưa rà|—|—|—|—|
|`study/main/main/bCTL.js`|`bCTL`|Chưa rà|—|—|—|—|
|`study/main/main/bF6G.js`|`bF6G`|Chưa rà|—|—|—|—|
|`study/main/main/bIM+.js`|`bIM+`|Chưa rà|—|—|—|—|
|`study/main/main/bOMt.js`|`bOMt`|Chưa rà|—|—|—|—|
|`study/main/main/bQZW.js`|`bQZW`|Chưa rà|—|—|—|—|
|`study/main/main/bQjk.js`|`bQjk`|Chưa rà|—|—|—|—|
|`study/main/main/bSL8.js`|`bSL8`|Chưa rà|—|—|—|—|
|`study/main/main/bVe7.js`|`bVe7`|Chưa rà|—|—|—|—|
|`study/main/main/bWsk.js`|`bWsk`|Chưa rà|—|—|—|—|
|`study/main/main/bXEZ.js`|`bXEZ`|Chưa rà|—|—|—|—|
|`study/main/main/bXNB.js`|`bXNB`|Chưa rà|—|—|—|—|
|`study/main/main/bXm7.js`|`bXm7`|Chưa rà|—|—|—|—|
|`study/main/main/bYM6.js`|`bYM6`|Chưa rà|—|—|—|—|
|`study/main/main/bbdC.js`|`bbdC`|Chưa rà|—|—|—|—|
|`study/main/main/bfOK.js`|`bfOK`|Chưa rà|—|—|—|—|
|`study/main/main/bfvK.js`|`bfvK`|Chưa rà|—|—|—|—|
|`study/main/main/bhjE.js`|`bhjE`|Chưa rà|—|—|—|—|
|`study/main/main/birp.js`|`birp`|Chưa rà|—|—|—|—|
|`study/main/main/bl3E.js`|`bl3E`|Chưa rà|—|—|—|—|
|`study/main/main/bpih.js`|`bpih`|Chưa rà|—|—|—|—|
|`study/main/main/bpjh.js`|`bpjh`|Chưa rà|—|—|—|—|
|`study/main/main/bqdI.js`|`bqdI`|Chưa rà|—|—|—|—|
|`study/main/main/bqz/.js`|`bqz/`|Chưa rà|—|—|—|—|
|`study/main/main/brIC.js`|`brIC`|Chưa rà|—|—|—|—|
|`study/main/main/busE.js`|`busE`|Chưa rà|—|—|—|—|
|`study/main/main/bvZ.js`|`/bvZ`|Chưa rà|—|—|—|—|
|`study/main/main/bvuK.js`|`bvuK`|Chưa rà|—|—|—|—|
|`study/main/main/bxKX.js`|`bxKX`|Chưa rà|—|—|—|—|
|`study/main/main/bxd5.js`|`bxd5`|Chưa rà|—|—|—|—|
|`study/main/main/bzos.js`|`bzos`|Chưa rà|—|—|—|—|
|`study/main/main/c0KM.js`|`c0KM`|Chưa rà|—|—|—|—|
|`study/main/main/c1Zp.js`|`c1Zp`|Chưa rà|—|—|—|—|
|`study/main/main/c21q.js`|`c21q`|Chưa rà|—|—|—|—|
|`study/main/main/c6wG.js`|`c6wG`|Chưa rà|—|—|—|—|
|`study/main/main/c7YD.js`|`c7YD`|Chưa rà|—|—|—|—|
|`study/main/main/c9UV.js`|`c9UV`|Chưa rà|—|—|—|—|
|`study/main/main/cFgT.js`|`cFgT`|Chưa rà|—|—|—|—|
|`study/main/main/cIbA.js`|`cIbA`|Chưa rà|—|—|—|—|
|`study/main/main/cIyb.js`|`cIyb`|Chưa rà|—|—|—|—|
|`study/main/main/cLPV.js`|`cLPV`|Chưa rà|—|—|—|—|
|`study/main/main/cLpG.js`|`cLpG`|Chưa rà|—|—|—|—|
|`study/main/main/cO5H.js`|`cO5H`|Chưa rà|—|—|—|—|
|`study/main/main/cOPa.js`|`cOPa`|Chưa rà|—|—|—|—|
|`study/main/main/cPNl.js`|`cPNl`|Chưa rà|—|—|—|—|
|`study/main/main/cRix.js`|`cRix`|Chưa rà|—|—|—|—|
|`study/main/main/cTwy.js`|`cTwy`|Chưa rà|—|—|—|—|
|`study/main/main/cUNJ.js`|`cUNJ`|Chưa rà|—|—|—|—|
|`study/main/main/cUo3.js`|`cUo3`|Chưa rà|—|—|—|—|
|`study/main/main/cWDS.js`|`cWDS`|Chưa rà|—|—|—|—|
|`study/main/main/cZjg.js`|`cZjg`|Chưa rà|—|—|—|—|
|`study/main/main/cZzy.js`|`cZzy`|Chưa rà|—|—|—|—|
|`study/main/main/cckQ.js`|`cckQ`|Chưa rà|—|—|—|—|
|`study/main/main/cdVy.js`|`cdVy`|Chưa rà|—|—|—|—|
|`study/main/main/ce7i.js`|`ce7i`|Chưa rà|—|—|—|—|
|`study/main/main/cfAG.js`|`cfAG`|Chưa rà|—|—|—|—|
|`study/main/main/cibw.js`|`cibw`|Chưa rà|—|—|—|—|
|`study/main/main/cj3i.js`|`cj3i`|Chưa rà|—|—|—|—|
|`study/main/main/ckZf.js`|`ckZf`|Chưa rà|—|—|—|—|
|`study/main/main/cnBV.js`|`cnBV`|Chưa rà|—|—|—|—|
|`study/main/main/cnL9.js`|`cnL9`|Chưa rà|—|—|—|—|
|`study/main/main/cuXR.js`|`cuXR`|Chưa rà|—|—|—|—|
|`study/main/main/cuh1.js`|`cuh1`|Chưa rà|—|—|—|—|
|`study/main/main/cv67.js`|`cv67`|Chưa rà|—|—|—|—|
|`study/main/main/czMo.js`|`czMo`|Chưa rà|—|—|—|—|
|`study/main/main/d04y.js`|`d04y`|Chưa rà|—|—|—|—|
|`study/main/main/d22t.js`|`d22t`|Chưa rà|—|—|—|—|
|`study/main/main/d4tf.js`|`d4tf`|Chưa rà|—|—|—|—|
|`study/main/main/d74q.js`|`d74q`|Chưa rà|—|—|—|—|
|`study/main/main/dBg+.js`|`dBg+`|Chưa rà|—|—|—|—|
|`study/main/main/dD9F.js`|`dD9F`|Chưa rà|—|—|—|—|
|`study/main/main/dFSO.js`|`dFSO`|Chưa rà|—|—|—|—|
|`study/main/main/dNwA.js`|`dNwA`|Chưa rà|—|—|—|—|
|`study/main/main/dOGX.js`|`dOGX`|Chưa rà|—|—|—|—|
|`study/main/main/dPec.js`|`dPec`|Chưa rà|—|—|—|—|
|`study/main/main/dPvw.js`|`dPvw`|Chưa rà|—|—|—|—|
|`study/main/main/db6u.js`|`db6u`|Chưa rà|—|—|—|—|
|`study/main/main/ddfm.js`|`ddfm`|Chưa rà|—|—|—|—|
|`study/main/main/deobfuscated.js`|—|Chưa rà|—|—|—|—|
|`study/main/main/diOI.js`|`diOI`|Chưa rà|—|—|—|—|
|`study/main/main/djrM.js`|`djrM`|Chưa rà|—|—|—|—|
|`study/main/main/dkYk.js`|`dkYk`|Chưa rà|—|—|—|—|
|`study/main/main/dnEP.js`|`dnEP`|Chưa rà|—|—|—|—|
|`study/main/main/dsbF.js`|`dsbF`|Chưa rà|—|—|—|—|
|`study/main/main/dt0z.js`|`dt0z`|Chưa rà|—|—|—|—|
|`study/main/main/dtjM.js`|`dtjM`|Chưa rà|—|—|—|—|
|`study/main/main/dw+o.js`|`dw+o`|Chưa rà|—|—|—|—|
|`study/main/main/e+ae.js`|`e+ae`|Chưa rà|—|—|—|—|
|`study/main/main/e4Nc.js`|`e4Nc`|Chưa rà|—|—|—|—|
|`study/main/main/e7zE.js`|`e7zE`|Chưa rà|—|—|—|—|
|`study/main/main/eA/Y.js`|`eA/Y`|Chưa rà|—|—|—|—|
|`study/main/main/eBEg.js`|`eBEg`|Chưa rà|—|—|—|—|
|`study/main/main/eBen.js`|`eBen`|Chưa rà|—|—|—|—|
|`study/main/main/eCJT.js`|`eCJT`|Chưa rà|—|—|—|—|
|`study/main/main/eDl+.js`|`eDl+`|Chưa rà|—|—|—|—|
|`study/main/main/eLHk.js`|`eLHk`|Chưa rà|—|—|—|—|
|`study/main/main/eLrU.js`|`eLrU`|Chưa rà|—|—|—|—|
|`study/main/main/ePA9.js`|`ePA9`|Chưa rà|—|—|—|—|
|`study/main/main/eUgh.js`|`eUgh`|Chưa rà|—|—|—|—|
|`study/main/main/eVKs.js`|`eVKs`|Chưa rà|—|—|—|—|
|`study/main/main/eVLP.js`|`eVLP`|Chưa rà|—|—|—|—|
|`study/main/main/eXoQ.js`|`eXoQ`|Chưa rà|—|—|—|—|
|`study/main/main/eZIG.js`|`eZIG`|Chưa rà|—|—|—|—|
|`study/main/main/eaBs.js`|`eaBs`|Chưa rà|—|—|—|—|
|`study/main/main/ebA4.js`|`ebA4`|Chưa rà|—|—|—|—|
|`study/main/main/ebwN.js`|`ebwN`|Chưa rà|—|—|—|—|
|`study/main/main/egyx.js`|`egyx`|Chưa rà|—|—|—|—|
|`study/main/main/ekgI.js`|`ekgI`|Chưa rà|—|—|—|—|
|`study/main/main/er0w.js`|`er0w`|Chưa rà|—|—|—|—|
|`study/main/main/eroO.js`|`eroO`|Chưa rà|—|—|—|—|
|`study/main/main/ewG4.js`|`ewG4`|Rỗng|—|—|—|—|
|`study/main/main/ex88.js`|`ex88`|Chưa rà|—|—|—|—|
|`study/main/main/ez9R.js`|`ez9R`|Chưa rà|—|—|—|—|
|`study/main/main/ezdo.js`|`ezdo`|Chưa rà|—|—|—|—|
|`study/main/main/f1TF.js`|`f1TF`|Chưa rà|—|—|—|—|
|`study/main/main/f2iV.js`|`f2iV`|Chưa rà|—|—|—|—|
|`study/main/main/f3hS.js`|`f3hS`|Chưa rà|—|—|—|—|
|`study/main/main/f3lG.js`|`f3lG`|Chưa rà|—|—|—|—|
|`study/main/main/f4Op.js`|`f4Op`|Chưa rà|—|—|—|—|
|`study/main/main/f5p1.js`|`f5p1`|Chưa rà|—|—|—|—|
|`study/main/main/f8od.js`|`f8od`|Chưa rà|—|—|—|—|
|`study/main/main/f9ZI.js`|`f9ZI`|Chưa rà|—|—|—|—|
|`study/main/main/fDnD.js`|`fDnD`|Chưa rà|—|—|—|—|
|`study/main/main/fEax.js`|`fEax`|Chưa rà|—|—|—|—|
|`study/main/main/fFCC.js`|`fFCC`|Chưa rà|—|—|—|—|
|`study/main/main/fGT3.js`|`fGT3`|Chưa rà|—|—|—|—|
|`study/main/main/fKzl.js`|`fKzl`|Chưa rà|—|—|—|—|
|`study/main/main/fMdM.js`|`fMdM`|Chưa rà|—|—|—|—|
|`study/main/main/fPcq.js`|`fPcq`|Chưa rà|—|—|—|—|
|`study/main/main/fPfv.js`|`fPfv`|Chưa rà|—|—|—|—|
|`study/main/main/fR8H.js`|`fR8H`|Chưa rà|—|—|—|—|
|`study/main/main/fUQU.js`|`fUQU`|Chưa rà|—|—|—|—|
|`study/main/main/fXKp.js`|`fXKp`|Chưa rà|—|—|—|—|
|`study/main/main/fYZ/.js`|`fYZ/`|Chưa rà|—|—|—|—|
|`study/main/main/fZFp.js`|`fZFp`|Chưa rà|—|—|—|—|
|`study/main/main/fbaH.js`|`fbaH`|Chưa rà|—|—|—|—|
|`study/main/main/fbdB.js`|`fbdB`|Chưa rà|—|—|—|—|
|`study/main/main/fc/q.js`|`fc/q`|Chưa rà|—|—|—|—|
|`study/main/main/ffs0.js`|`ffs0`|Chưa rà|—|—|—|—|
|`study/main/main/fhe8.js`|`fhe8`|Chưa rà|—|—|—|—|
|`study/main/main/fipc.js`|`fipc`|Chưa rà|—|—|—|—|
|`study/main/main/fkoK.js`|`fkoK`|Chưa rà|—|—|—|—|
|`study/main/main/fmPE.js`|`fmPE`|Chưa rà|—|—|—|—|
|`study/main/main/fo04.js`|`fo04`|Chưa rà|—|—|—|—|
|`study/main/main/fsN4.js`|`fsN4`|Chưa rà|—|—|—|—|
|`study/main/main/fsQs.js`|`fsQs`|Chưa rà|—|—|—|—|
|`study/main/main/fzPg.js`|`fzPg`|Chưa rà|—|—|—|—|
|`study/main/main/g+8e.js`|`g+8e`|Chưa rà|—|—|—|—|
|`study/main/main/g+yy.js`|`g+yy`|Chưa rà|—|—|—|—|
|`study/main/main/g2K1.js`|`g2K1`|Chưa rà|—|—|—|—|
|`study/main/main/g4iU.js`|`g4iU`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/g55F.js`|`g55F`|Chưa rà|—|—|—|—|
|`study/main/main/g6v/.js`|`g6v/`|Chưa rà|—|—|—|—|
|`study/main/main/g74s.js`|`g74s`|Chưa rà|—|—|—|—|
|`study/main/main/gLCW.js`|`gLCW`|Chưa rà|—|—|—|—|
|`study/main/main/gLGQ.js`|`gLGQ`|Chưa rà|—|—|—|—|
|`study/main/main/gLwZ.js`|`gLwZ`|Chưa rà|—|—|—|—|
|`study/main/main/gPyz.js`|`gPyz`|Chưa rà|—|—|—|—|
|`study/main/main/gR4b.js`|`gR4b`|Chưa rà|—|—|—|—|
|`study/main/main/gSyM.js`|`gSyM`|Chưa rà|—|—|—|—|
|`study/main/main/gVVK.js`|`gVVK`|Chưa rà|—|—|—|—|
|`study/main/main/gXnL.js`|`gXnL`|Chưa rà|—|—|—|—|
|`study/main/main/gYso.js`|`gYso`|Chưa rà|—|—|—|—|
|`study/main/main/gZ/1.js`|`gZ/1`|Chưa rà|—|—|—|—|
|`study/main/main/gb/T.js`|`gb/T`|Chưa rà|—|—|—|—|
|`study/main/main/gekB.js`|`gekB`|Chưa rà|—|—|—|—|
|`study/main/main/gjCT.js`|`gjCT`|Chưa rà|—|—|—|—|
|`study/main/main/glkn.js`|`glkn`|Chưa rà|—|—|—|—|
|`study/main/main/glrk.js`|`glrk`|Chưa rà|—|—|—|—|
|`study/main/main/gmWB.js`|`gmWB`|Chưa rà|—|—|—|—|
|`study/main/main/gn3U.js`|`gn3U`|Chưa rà|—|—|—|—|
|`study/main/main/gpS1.js`|`gpS1`|Chưa rà|—|—|—|—|
|`study/main/main/gq9c.js`|`gq9c`|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#sync-128)|—|
|`study/main/main/gsBV.js`|`gsBV`|Chưa rà|—|—|—|—|
|`study/main/main/gyOB.js`|`gyOB`|Chưa rà|—|—|—|—|
|`study/main/main/gzrF.js`|`gzrF`|Chưa rà|—|—|—|—|
|`study/main/main/h+6H.js`|`h+6H`|Chưa rà|—|—|—|—|
|`study/main/main/h0FH.js`|`h0FH`|Chưa rà|—|—|—|—|
|`study/main/main/h0S/.js`|`h0S/`|Chưa rà|—|—|—|—|
|`study/main/main/hAuD.js`|`hAuD`|Chưa rà|—|—|—|—|
|`study/main/main/hCQT.js`|`hCQT`|Chưa rà|—|—|—|—|
|`study/main/main/hHSr.js`|`hHSr`|Chưa rà|—|—|—|—|
|`study/main/main/hKrs.js`|`hKrs`|Chưa rà|—|—|—|—|
|`study/main/main/hNz9.js`|`hNz9`|Chưa rà|—|—|—|—|
|`study/main/main/hOFJ.js`|`hOFJ`|Chưa rà|—|—|—|—|
|`study/main/main/hQeU.js`|`hQeU`|Chưa rà|—|—|—|—|
|`study/main/main/hQkV.js`|`hQkV`|Chưa rà|—|—|—|—|
|`study/main/main/hSOt.js`|`hSOt`|Chưa rà|—|—|—|—|
|`study/main/main/hU+V.js`|`hU+V`|Chưa rà|—|—|—|—|
|`study/main/main/hZSv.js`|`hZSv`|Chưa rà|—|—|—|—|
|`study/main/main/hZq2.js`|`hZq2`|Chưa rà|—|—|—|—|
|`study/main/main/hd4z.js`|`hd4z`|Chưa rà|—|—|—|—|
|`study/main/main/hgxZ.js`|`hgxZ`|Chưa rà|—|—|—|—|
|`study/main/main/hh1v.js`|`hh1v`|Chưa rà|—|—|—|—|
|`study/main/main/hj6s.js`|`hj6s`|Chưa rà|—|—|—|—|
|`study/main/main/hkEV.js`|`hkEV`|Chưa rà|—|—|—|—|
|`study/main/main/hnKe.js`|`hnKe`|Chưa rà|—|—|—|—|
|`study/main/main/honF.js`|`honF`|Chưa rà|—|—|—|—|
|`study/main/main/hsid.js`|`hsid`|Chưa rà|—|—|—|—|
|`study/main/main/htfN.js`|`htfN`|Chưa rà|—|—|—|—|
|`study/main/main/hwZC.js`|`hwZC`|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#media-44)|—|
|`study/main/main/hwdV.js`|`hwdV`|Chưa rà|—|—|—|—|
|`study/main/main/hwpZ.js`|`hwpZ`|Chưa rà|—|—|—|—|
|`study/main/main/hxO.js`|`/hxO`|Chưa rà|—|—|—|—|
|`study/main/main/hyoZ.js`|`hyoZ`|Chưa rà|—|—|—|—|
|`study/main/main/hypo.js`|`hypo`|Chưa rà|—|—|—|—|
|`study/main/main/hzFW.js`|`hzFW`|Chưa rà|—|—|—|—|
|`study/main/main/i3ZC.js`|`i3ZC`|Chưa rà|—|—|—|—|
|`study/main/main/i3eE.js`|`i3eE`|Chưa rà|—|—|—|—|
|`study/main/main/i6mH.js`|`i6mH`|Chưa rà|—|—|—|—|
|`study/main/main/i9Wf.js`|`i9Wf`|Chưa rà|—|—|—|—|
|`study/main/main/iD3V.js`|`iD3V`|Chưa rà|—|—|—|—|
|`study/main/main/iEDd.js`|`iEDd`|Chưa rà|—|—|—|—|
|`study/main/main/iFDN.js`|`iFDN`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/archive.go](internal/desktop/archive.go)|—|[4](docs/JS-EVIDENCE.md#sync-138)|—|
|`study/main/main/iFxG.js`|`iFxG`|Chưa rà|—|—|—|—|
|`study/main/main/iGh7.js`|`iGh7`|Chưa rà|—|—|—|—|
|`study/main/main/iIBh.js`|`iIBh`|Chưa rà|—|—|—|—|
|`study/main/main/iOlg.js`|`iOlg`|Chưa rà|—|—|—|—|
|`study/main/main/iSVu.js`|`iSVu`|Chưa rà|—|—|—|—|
|`study/main/main/iYuL.js`|`iYuL`|Chưa rà|—|—|—|—|
|`study/main/main/ibJV.js`|`ibJV`|Chưa rà|—|—|—|—|
|`study/main/main/ibl3.js`|`ibl3`|Chưa rà|—|—|—|—|
|`study/main/main/icBU.js`|`icBU`|Chưa rà|—|—|—|—|
|`study/main/main/if72.js`|`if72`|Chưa rà|—|—|—|—|
|`study/main/main/igA5.js`|`igA5`|Chưa rà|—|—|—|—|
|`study/main/main/igLU.js`|`igLU`|Chưa rà|—|—|—|—|
|`study/main/main/igW/.js`|`igW/`|Chưa rà|—|—|—|—|
|`study/main/main/ijAY.js`|`ijAY`|Chưa rà|—|—|—|—|
|`study/main/main/inJM.js`|`inJM`|Chưa rà|—|—|—|—|
|`study/main/main/index.js`|`0`|Chưa rà|—|—|—|—|
|`study/main/main/iqBP.js`|`iqBP`|Chưa rà|—|—|—|—|
|`study/main/main/iqFI.js`|`iqFI`|Chưa rà|—|—|—|—|
|`study/main/main/iqN/.js`|`iqN/`|Chưa rà|—|—|—|—|
|`study/main/main/irOh.js`|`irOh`|Chưa rà|—|—|—|—|
|`study/main/main/irp2.js`|`irp2`|Chưa rà|—|—|—|—|
|`study/main/main/isqf.js`|`isqf`|Chưa rà|—|—|—|—|
|`study/main/main/itLX.js`|`itLX`|Chưa rà|—|—|—|—|
|`study/main/main/iwXt.js`|`iwXt`|Chưa rà|—|—|—|—|
|`study/main/main/j3xw.js`|`j3xw`|Chưa rà|—|—|—|—|
|`study/main/main/j5wa.js`|`j5wa`|Chưa rà|—|—|—|—|
|`study/main/main/j6F3.js`|`j6F3`|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go), [internal/desktop/events.go](internal/desktop/events.go) +3|—|[11](docs/JS-EVIDENCE.md#desktop-70)|—|
|`study/main/main/j6JD.js`|`j6JD`|Chưa rà|—|—|—|—|
|`study/main/main/j6Qk.js`|`j6Qk`|Đã đọc đoạn|[internal/desktop/notif_popup_windows.go](internal/desktop/notif_popup_windows.go), [internal/desktop/notif_render.go](internal/desktop/notif_render.go), [internal/desktop/crop.go](internal/desktop/crop.go) +1|—|[3](docs/JS-EVIDENCE.md#desktop-77)|—|
|`study/main/main/j6TC.js`|`j6TC`|Chưa rà|—|—|—|—|
|`study/main/main/j9QD.js`|`j9QD`|Chưa rà|—|—|—|—|
|`study/main/main/jADw.js`|`jADw`|Chưa rà|—|—|—|—|
|`study/main/main/jBmD.js`|`jBmD`|Chưa rà|—|—|—|—|
|`study/main/main/jDHv.js`|`jDHv`|Chưa rà|—|—|—|—|
|`study/main/main/jENR.js`|`jENR`|Chưa rà|—|—|—|—|
|`study/main/main/jF8c.js`|`jF8c`|Chưa rà|—|—|—|—|
|`study/main/main/jGDt.js`|`jGDt`|Chưa rà|—|—|—|—|
|`study/main/main/jGO8.js`|`jGO8`|Chưa rà|—|—|—|—|
|`study/main/main/jK02.js`|`jK02`|Chưa rà|—|—|—|—|
|`study/main/main/jKBE.js`|`jKBE`|Chưa rà|—|—|—|—|
|`study/main/main/jKqA.js`|`jKqA`|Chưa rà|—|—|—|—|
|`study/main/main/jMEt.js`|`jMEt`|Chưa rà|—|—|—|—|
|`study/main/main/jMmK.js`|`jMmK`|Chưa rà|—|—|—|—|
|`study/main/main/jO2K.js`|`jO2K`|Chưa rà|—|—|—|—|
|`study/main/main/jO9C.js`|`jO9C`|Chưa rà|—|—|—|—|
|`study/main/main/jR/Q.js`|`jR/Q`|Chưa rà|—|—|—|—|
|`study/main/main/jUeY.js`|`jUeY`|Chưa rà|—|—|—|—|
|`study/main/main/jVS+.js`|`jVS+`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#sync-59)|—|
|`study/main/main/jVWQ.js`|`jVWQ`|Chưa rà|—|—|—|—|
|`study/main/main/jVdC.js`|`jVdC`|Chưa rà|—|—|—|—|
|`study/main/main/jWEn.js`|`jWEn`|Chưa rà|—|—|—|—|
|`study/main/main/jWj9.js`|`jWj9`|Chưa rà|—|—|—|—|
|`study/main/main/jX2W.js`|`jX2W`|Chưa rà|—|—|—|—|
|`study/main/main/ja2.js`|`/ja2`|Chưa rà|—|—|—|—|
|`study/main/main/jfSC.js`|`jfSC`|Chưa rà|—|—|—|—|
|`study/main/main/jgF9.js`|`jgF9`|Chưa rà|—|—|—|—|
|`study/main/main/jgdE.js`|`jgdE`|Chưa rà|—|—|—|—|
|`study/main/main/jlTf.js`|`jlTf`|Chưa rà|—|—|—|—|
|`study/main/main/jle/.js`|`jle/`|Chưa rà|—|—|—|—|
|`study/main/main/jnO4.js`|`jnO4`|Chưa rà|—|—|—|—|
|`study/main/main/jnyy.js`|`jnyy`|Chưa rà|—|—|—|—|
|`study/main/main/joXu.js`|`joXu`|Chưa rà|—|—|—|—|
|`study/main/main/juUo.js`|`juUo`|Chưa rà|—|—|—|—|
|`study/main/main/jx5j.js`|`jx5j`|Chưa rà|—|—|—|—|
|`study/main/main/k+1r.js`|`k+1r`|Chưa rà|—|—|—|—|
|`study/main/main/k4W9.js`|`k4W9`|Chưa rà|—|—|—|—|
|`study/main/main/k4gg.js`|`k4gg`|Chưa rà|—|—|—|—|
|`study/main/main/kCR7.js`|`kCR7`|Chưa rà|—|—|—|—|
|`study/main/main/kEOa.js`|`kEOa`|Chưa rà|—|—|—|—|
|`study/main/main/kFM4.js`|`kFM4`|Chưa rà|—|—|—|—|
|`study/main/main/kMf4.js`|`kMf4`|Chưa rà|—|—|—|—|
|`study/main/main/kMlu.js`|`kMlu`|Chưa rà|—|—|—|—|
|`study/main/main/kOOl.js`|`kOOl`|Chưa rà|—|—|—|—|
|`study/main/main/kOpN.js`|`kOpN`|Chưa rà|—|—|—|—|
|`study/main/main/kPHX.js`|`kPHX`|Chưa rà|—|—|—|—|
|`study/main/main/kR0C.js`|`kR0C`|Chưa rà|—|—|—|—|
|`study/main/main/kRJp.js`|`kRJp`|Chưa rà|—|—|—|—|
|`study/main/main/kRrI.js`|`kRrI`|Chưa rà|—|—|—|—|
|`study/main/main/kUq7.js`|`kUq7`|Chưa rà|—|—|—|—|
|`study/main/main/kYBA.js`|`kYBA`|Chưa rà|—|—|—|—|
|`study/main/main/kabX.js`|`kabX`|Chưa rà|—|—|—|—|
|`study/main/main/kbA8.js`|`kbA8`|Chưa rà|—|—|—|—|
|`study/main/main/kekF.js`|`kekF`|Chưa rà|—|—|—|—|
|`study/main/main/kiQV.js`|`kiQV`|Chưa rà|—|—|—|—|
|`study/main/main/km3+.js`|`km3+`|Chưa rà|—|—|—|—|
|`study/main/main/kpp9.js`|`kpp9`|Chưa rà|—|—|—|—|
|`study/main/main/ksIU.js`|`ksIU`|Chưa rà|—|—|—|—|
|`study/main/main/kzk9.js`|`kzk9`|Chưa rà|—|—|—|—|
|`study/main/main/l49+.js`|`l49+`|Chưa rà|—|—|—|—|
|`study/main/main/l5ep.js`|`l5ep`|Chưa rà|—|—|—|—|
|`study/main/main/lJG1.js`|`lJG1`|Chưa rà|—|—|—|—|
|`study/main/main/lL4J.js`|`lL4J`|Chưa rà|—|—|—|—|
|`study/main/main/lLtp.js`|`lLtp`|Chưa rà|—|—|—|—|
|`study/main/main/lMq5.js`|`lMq5`|Chưa rà|—|—|—|—|
|`study/main/main/lPSh.js`|`lPSh`|Chưa rà|—|—|—|—|
|`study/main/main/lPiR.js`|`lPiR`|Chưa rà|—|—|—|—|
|`study/main/main/lQ9Q.js`|`lQ9Q`|Chưa rà|—|—|—|—|
|`study/main/main/lQuR.js`|`lQuR`|Chưa rà|—|—|—|—|
|`study/main/main/lSCD.js`|`lSCD`|Chưa rà|—|—|—|—|
|`study/main/main/lSNA.js`|`lSNA`|Chưa rà|—|—|—|—|
|`study/main/main/lUm7.js`|`lUm7`|Chưa rà|—|—|—|—|
|`study/main/main/lXYu.js`|`lXYu`|Chưa rà|—|—|—|—|
|`study/main/main/lXb1.js`|`lXb1`|Chưa rà|—|—|—|—|
|`study/main/main/lXzo.js`|`lXzo`|Chưa rà|—|—|—|—|
|`study/main/main/lYtQ.js`|`lYtQ`|Chưa rà|—|—|—|—|
|`study/main/main/lc+2.js`|`lc+2`|Chưa rà|—|—|—|—|
|`study/main/main/lehO.js`|`lehO`|Chưa rà|—|—|—|—|
|`study/main/main/lgnt.js`|`lgnt`|Chưa rà|—|—|—|—|
|`study/main/main/ljhN.js`|`ljhN`|Chưa rà|—|—|—|—|
|`study/main/main/ljxA.js`|`ljxA`|Chưa rà|—|—|—|—|
|`study/main/main/lkcE.js`|`lkcE`|Chưa rà|—|—|—|—|
|`study/main/main/lm0R.js`|`lm0R`|Chưa rà|—|—|—|—|
|`study/main/main/lnAm.js`|`lnAm`|Chưa rà|—|—|—|—|
|`study/main/main/lnE3.js`|`lnE3`|Chưa rà|—|—|—|—|
|`study/main/main/lnHV.js`|`lnHV`|Chưa rà|—|—|—|—|
|`study/main/main/loYQ.js`|`loYQ`|Chưa rà|—|—|—|—|
|`study/main/main/lrmY.js`|`lrmY`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/lrpe.js`|`lrpe`|Chưa rà|—|—|—|—|
|`study/main/main/lsb7.js`|`lsb7`|Chưa rà|—|—|—|—|
|`study/main/main/ltny.js`|`ltny`|Chưa rà|—|—|—|—|
|`study/main/main/lyxo.js`|`lyxo`|Chưa rà|—|—|—|—|
|`study/main/main/m22.js`|`/m22`|Chưa rà|—|—|—|—|
|`study/main/main/m5+h.js`|`m5+h`|Chưa rà|—|—|—|—|
|`study/main/main/m5k+.js`|`m5k+`|Chưa rà|—|—|—|—|
|`study/main/main/m6FW.js`|`m6FW`|Đã đọc đoạn|[internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go), [internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[2](docs/JS-EVIDENCE.md#media-29)|—|
|`study/main/main/m7LJ.js`|`m7LJ`|Chưa rà|—|—|—|—|
|`study/main/main/m9PU.js`|`m9PU`|Chưa rà|—|—|—|—|
|`study/main/main/mBxU.js`|`mBxU`|Chưa rà|—|—|—|—|
|`study/main/main/mF9A.js`|`mF9A`|Chưa rà|—|—|—|—|
|`study/main/main/mH/u.js`|`mH/u`|Chưa rà|—|—|—|—|
|`study/main/main/mHny.js`|`mHny`|Chưa rà|—|—|—|—|
|`study/main/main/mNvP.js`|`mNvP`|Chưa rà|—|—|—|—|
|`study/main/main/mUMT.js`|`mUMT`|Chưa rà|—|—|—|—|
|`study/main/main/mWoq.js`|`mWoq`|Chưa rà|—|—|—|—|
|`study/main/main/mXDK.js`|`mXDK`|Chưa rà|—|—|—|—|
|`study/main/main/mZzu.js`|`mZzu`|Chưa rà|—|—|—|—|
|`study/main/main/mdPL.js`|`mdPL`|Chưa rà|—|—|—|—|
|`study/main/main/mdsp.js`|`mdsp`|Chưa rà|—|—|—|—|
|`study/main/main/mf6J.js`|`mf6J`|Chưa rà|—|—|—|—|
|`study/main/main/mmos.js`|`mmos`|Chưa rà|—|—|—|—|
|`study/main/main/moCT.js`|`moCT`|Chưa rà|—|—|—|—|
|`study/main/main/mpOJ.js`|`mpOJ`|Chưa rà|—|—|—|—|
|`study/main/main/mqPU.js`|`mqPU`|Chưa rà|—|—|—|—|
|`study/main/main/mrdr.js`|`mrdr`|Chưa rà|—|—|—|—|
|`study/main/main/msIP.js`|`msIP`|Chưa rà|—|—|—|—|
|`study/main/main/mw/K.js`|`mw/K`|Chưa rà|—|—|—|—|
|`study/main/main/mwFN.js`|`mwFN`|Chưa rà|—|—|—|—|
|`study/main/main/mwIZ.js`|`mwIZ`|Chưa rà|—|—|—|—|
|`study/main/main/mx6n.js`|`mx6n`|Chưa rà|—|—|—|—|
|`study/main/main/mxZZ.js`|`mxZZ`|Chưa rà|—|—|—|—|
|`study/main/main/mzek.js`|`mzek`|Chưa rà|—|—|—|—|
|`study/main/main/n3va.js`|`n3va`|Chưa rà|—|—|—|—|
|`study/main/main/n5c.js`|`/n5c`|Chưa rà|—|—|—|—|
|`study/main/main/nAZb.js`|`nAZb`|Chưa rà|—|—|—|—|
|`study/main/main/nDv2.js`|`nDv2`|Chưa rà|—|—|—|—|
|`study/main/main/nICQ.js`|`nICQ`|Chưa rà|—|—|—|—|
|`study/main/main/nL81.js`|`nL81`|Chưa rà|—|—|—|—|
|`study/main/main/nMWc.js`|`nMWc`|Chưa rà|—|—|—|—|
|`study/main/main/nQyA.js`|`nQyA`|Chưa rà|—|—|—|—|
|`study/main/main/nR7o.js`|`nR7o`|Chưa rà|—|—|—|—|
|`study/main/main/nTkf.js`|`nTkf`|Chưa rà|—|—|—|—|
|`study/main/main/nY/Y.js`|`nY/Y`|Chưa rà|—|—|—|—|
|`study/main/main/nb/l.js`|`nb/l`|Chưa rà|—|—|—|—|
|`study/main/main/ndDP.js`|`ndDP`|Chưa rà|—|—|—|—|
|`study/main/main/ngh0.js`|`ngh0`|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-11)|—|
|`study/main/main/nhJq.js`|`nhJq`|Chưa rà|—|—|—|—|
|`study/main/main/nhcp.js`|`nhcp`|Rỗng|—|—|—|—|
|`study/main/main/nmnc.js`|`nmnc`|Chưa rà|—|—|—|—|
|`study/main/main/nnli.js`|`nnli`|Chưa rà|—|—|—|—|
|`study/main/main/ntjm.js`|`ntjm`|Chưa rà|—|—|—|—|
|`study/main/main/ntrT.js`|`ntrT`|Chưa rà|—|—|—|—|
|`study/main/main/nu5z.js`|`nu5z`|Chưa rà|—|—|—|—|
|`study/main/main/nyYc.js`|`nyYc`|Chưa rà|—|—|—|—|
|`study/main/main/o+6O.js`|`o+6O`|Chưa rà|—|—|—|—|
|`study/main/main/o1bE.js`|`o1bE`|Chưa rà|—|—|—|—|
|`study/main/main/o7f7.js`|`o7f7`|Chưa rà|—|—|—|—|
|`study/main/main/oEZn.js`|`oEZn`|Chưa rà|—|—|—|—|
|`study/main/main/oKM5.js`|`oKM5`|Chưa rà|—|—|—|—|
|`study/main/main/oPEB.js`|`oPEB`|Chưa rà|—|—|—|—|
|`study/main/main/oPU.js`|`/oPU`|Chưa rà|—|—|—|—|
|`study/main/main/oPp/.js`|`oPp/`|Chưa rà|—|—|—|—|
|`study/main/main/oRsZ.js`|`oRsZ`|Đã đọc đoạn|[internal/desktop/stickers.go](internal/desktop/stickers.go)|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[2](docs/JS-EVIDENCE.md#media-45)|—|
|`study/main/main/oRuE.js`|`oRuE`|Chưa rà|—|—|—|—|
|`study/main/main/oXif.js`|`oXif`|Chưa rà|—|—|—|—|
|`study/main/main/oaIa.js`|`oaIa`|Chưa rà|—|—|—|—|
|`study/main/main/ob6U.js`|`ob6U`|Chưa rà|—|—|—|—|
|`study/main/main/ohE5.js`|`ohE5`|Chưa rà|—|—|—|—|
|`study/main/main/ojpJ.js`|`ojpJ`|Chưa rà|—|—|—|—|
|`study/main/main/okAK.js`|`okAK`|Chưa rà|—|—|—|—|
|`study/main/main/onxW.js`|`onxW`|Chưa rà|—|—|—|—|
|`study/main/main/ooQL.js`|`ooQL`|Chưa rà|—|—|—|—|
|`study/main/main/osAj.js`|`osAj`|Chưa rà|—|—|—|—|
|`study/main/main/ot/0.js`|`ot/0`|Chưa rà|—|—|—|—|
|`study/main/main/ou5d.js`|`ou5d`|Chưa rà|—|—|—|—|
|`study/main/main/owjw.js`|`owjw`|Chưa rà|—|—|—|—|
|`study/main/main/oxjq.js`|`oxjq`|Chưa rà|—|—|—|—|
|`study/main/main/oyvS.js`|`oyvS`|Chưa rà|—|—|—|—|
|`study/main/main/oz23.js`|`oz23`|Chưa rà|—|—|—|—|
|`study/main/main/oztW.js`|`oztW`|Chưa rà|—|—|—|—|
|`study/main/main/p4FW.js`|`p4FW`|Chưa rà|—|—|—|—|
|`study/main/main/pA7S.js`|`pA7S`|Chưa rà|—|—|—|—|
|`study/main/main/pAZ0.js`|`pAZ0`|Chưa rà|—|—|—|—|
|`study/main/main/pF/J.js`|`pF/J`|Chưa rà|—|—|—|—|
|`study/main/main/pFPG.js`|`pFPG`|Chưa rà|—|—|—|—|
|`study/main/main/pFuz.js`|`pFuz`|Chưa rà|—|—|—|—|
|`study/main/main/pGKS.js`|`pGKS`|Chưa rà|—|—|—|—|
|`study/main/main/pLyX.js`|`pLyX`|Chưa rà|—|—|—|—|
|`study/main/main/pM5F.js`|`pM5F`|Chưa rà|—|—|—|—|
|`study/main/main/pMzR.js`|`pMzR`|Chưa rà|—|—|—|—|
|`study/main/main/pP8i.js`|`pP8i`|Chưa rà|—|—|—|—|
|`study/main/main/pRPw.js`|`pRPw`|Đã đọc đoạn|—|—|[2](docs/JS-EVIDENCE.md#desktop-81)|—|
|`study/main/main/pRxM.js`|`pRxM`|Chưa rà|—|—|—|—|
|`study/main/main/pS/f.js`|`pS/f`|Chưa rà|—|—|—|—|
|`study/main/main/pS9Y.js`|`pS9Y`|Chưa rà|—|—|—|—|
|`study/main/main/pSRY.js`|`pSRY`|Chưa rà|—|—|—|—|
|`study/main/main/pTKM.js`|`pTKM`|Chưa rà|—|—|—|—|
|`study/main/main/pVYv.js`|`pVYv`|Chưa rà|—|—|—|—|
|`study/main/main/pXAF.js`|`pXAF`|Chưa rà|—|—|—|—|
|`study/main/main/pY1j.js`|`pY1j`|Chưa rà|—|—|—|—|
|`study/main/main/pYq5.js`|`pYq5`|Chưa rà|—|—|—|—|
|`study/main/main/pa5I.js`|`pa5I`|Chưa rà|—|—|—|—|
|`study/main/main/peYA.js`|`peYA`|Chưa rà|—|—|—|—|
|`study/main/main/pjif.js`|`pjif`|Chưa rà|—|—|—|—|
|`study/main/main/pkW7.js`|`pkW7`|Chưa rà|—|—|—|—|
|`study/main/main/pltu.js`|`pltu`|Chưa rà|—|—|—|—|
|`study/main/main/poPE.js`|`poPE`|Chưa rà|—|—|—|—|
|`study/main/main/ppGB.js`|`ppGB`|Chưa rà|—|—|—|—|
|`study/main/main/pzZA.js`|`pzZA`|Chưa rà|—|—|—|—|
|`study/main/main/q1Jy.js`|`q1Jy`|Chưa rà|—|—|—|—|
|`study/main/main/q1xB.js`|`q1xB`|Chưa rà|—|—|—|—|
|`study/main/main/q94S.js`|`q94S`|Chưa rà|—|—|—|—|
|`study/main/main/qAY7.js`|`qAY7`|Chưa rà|—|—|—|—|
|`study/main/main/qBft.js`|`qBft`|Chưa rà|—|—|—|—|
|`study/main/main/qEvd.js`|`qEvd`|Chưa rà|—|—|—|—|
|`study/main/main/qFsm.js`|`qFsm`|Chưa rà|—|—|—|—|
|`study/main/main/qGip.js`|`qGip`|Chưa rà|—|—|—|—|
|`study/main/main/qJsZ.js`|`qJsZ`|Chưa rà|—|—|—|—|
|`study/main/main/qKSY.js`|`qKSY`|Chưa rà|—|—|—|—|
|`study/main/main/qM6L.js`|`qM6L`|Chưa rà|—|—|—|—|
|`study/main/main/qOX6.js`|`qOX6`|Chưa rà|—|—|—|—|
|`study/main/main/qSUv.js`|`qSUv`|Chưa rà|—|—|—|—|
|`study/main/main/qUfe.js`|`qUfe`|Chưa rà|—|—|—|—|
|`study/main/main/qeoA.js`|`qeoA`|Chưa rà|—|—|—|—|
|`study/main/main/qkOD.js`|`qkOD`|Chưa rà|—|—|—|—|
|`study/main/main/qkcG.js`|`qkcG`|Chưa rà|—|—|—|—|
|`study/main/main/qn17.js`|`qn17`|Chưa rà|—|—|—|—|
|`study/main/main/qoGn.js`|`qoGn`|Chưa rà|—|—|—|—|
|`study/main/main/qpwH.js`|`qpwH`|Chưa rà|—|—|—|—|
|`study/main/main/qrue.js`|`qrue`|Chưa rà|—|—|—|—|
|`study/main/main/qt7G.js`|`qt7G`|Chưa rà|—|—|—|—|
|`study/main/main/qu8F.js`|`qu8F`|Chưa rà|—|—|—|—|
|`study/main/main/qvJo.js`|`qvJo`|Chưa rà|—|—|—|—|
|`study/main/main/qyuN.js`|`qyuN`|Chưa rà|—|—|—|—|
|`study/main/main/r+D/.js`|`r+D/`|Chưa rà|—|—|—|—|
|`study/main/main/r1uz.js`|`r1uz`|Chưa rà|—|—|—|—|
|`study/main/main/r4qL.js`|`r4qL`|Chưa rà|—|—|—|—|
|`study/main/main/rB4H.js`|`rB4H`|Chưa rà|—|—|—|—|
|`study/main/main/rCOr.js`|`rCOr`|Chưa rà|—|—|—|—|
|`study/main/main/rCQs.js`|`rCQs`|Chưa rà|—|—|—|—|
|`study/main/main/rFEu.js`|`rFEu`|Chưa rà|—|—|—|—|
|`study/main/main/rIrU.js`|`rIrU`|Chưa rà|—|—|—|—|
|`study/main/main/rKPM.js`|`rKPM`|Chưa rà|—|—|—|—|
|`study/main/main/rKVr.js`|`rKVr`|Chưa rà|—|—|—|—|
|`study/main/main/rPnE.js`|`rPnE`|Chưa rà|—|—|—|—|
|`study/main/main/rSST.js`|`rSST`|Chưa rà|—|—|—|—|
|`study/main/main/rWMq.js`|`rWMq`|Chưa rà|—|—|—|—|
|`study/main/main/rXFu.js`|`rXFu`|Chưa rà|—|—|—|—|
|`study/main/main/rY0A.js`|`rY0A`|Chưa rà|—|—|—|—|
|`study/main/main/raLr.js`|`raLr`|Chưa rà|—|—|—|—|
|`study/main/main/rbXx.js`|`rbXx`|Chưa rà|—|—|—|—|
|`study/main/main/rdC+.js`|`rdC+`|Chưa rà|—|—|—|—|
|`study/main/main/rfnr.js`|`rfnr`|Chưa rà|—|—|—|—|
|`study/main/main/rfoB.js`|`rfoB`|Chưa rà|—|—|—|—|
|`study/main/main/rgDh.js`|`rgDh`|Chưa rà|—|—|—|—|
|`study/main/main/rkiK.js`|`rkiK`|Chưa rà|—|—|—|—|
|`study/main/main/rlKW.js`|`rlKW`|Chưa rà|—|—|—|—|
|`study/main/main/roQ+.js`|`roQ+`|Chưa rà|—|—|—|—|
|`study/main/main/rors.js`|`rors`|Chưa rà|—|—|—|—|
|`study/main/main/rp9B.js`|`rp9B`|Chưa rà|—|—|—|—|
|`study/main/main/rpyf.js`|`rpyf`|Chưa rà|—|—|—|—|
|`study/main/main/rttU.js`|`rttU`|Chưa rà|—|—|—|—|
|`study/main/main/rw62.js`|`rw62`|Đã đọc đoạn|[internal/desktop/profiles.go](internal/desktop/profiles.go), [internal/desktop/attachment.go](internal/desktop/attachment.go)|—|[1](docs/JS-EVIDENCE.md#runtime-31)|—|
|`study/main/main/rznp.js`|`rznp`|Chưa rà|—|—|—|—|
|`study/main/main/s+ix.js`|`s+ix`|Chưa rà|—|—|—|—|
|`study/main/main/s+uk.js`|`s+uk`|Chưa rà|—|—|—|—|
|`study/main/main/s8mH.js`|`s8mH`|Chưa rà|—|—|—|—|
|`study/main/main/sCty.js`|`sCty`|Chưa rà|—|—|—|—|
|`study/main/main/sEf8.js`|`sEf8`|Chưa rà|—|—|—|—|
|`study/main/main/sF7.js`|`/sF7`|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#desktop-82)|—|
|`study/main/main/sJ5P.js`|`sJ5P`|Chưa rà|—|—|—|—|
|`study/main/main/sJ85.js`|`sJ85`|Chưa rà|—|—|—|—|
|`study/main/main/sKSJ.js`|`sKSJ`|Chưa rà|—|—|—|—|
|`study/main/main/sQiz.js`|`sQiz`|Chưa rà|—|—|—|—|
|`study/main/main/sRf1.js`|`sRf1`|Chưa rà|—|—|—|—|
|`study/main/main/sSGM.js`|`sSGM`|Chưa rà|—|—|—|—|
|`study/main/main/sWr8.js`|`sWr8`|Chưa rà|—|—|—|—|
|`study/main/main/sX+.js`|`/sX+`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/sZU/.js`|`sZU/`|Chưa rà|—|—|—|—|
|`study/main/main/sZro.js`|`sZro`|Chưa rà|—|—|—|—|
|`study/main/main/sagk.js`|`sagk`|Chưa rà|—|—|—|—|
|`study/main/main/sc+k.js`|`sc+k`|Chưa rà|—|—|—|—|
|`study/main/main/sd9y.js`|`sd9y`|Chưa rà|—|—|—|—|
|`study/main/main/sgUo.js`|`sgUo`|Chưa rà|—|—|—|—|
|`study/main/main/sgbg.js`|`sgbg`|Chưa rà|—|—|—|—|
|`study/main/main/sgrp.js`|`sgrp`|Chưa rà|—|—|—|—|
|`study/main/main/shjB.js`|`shjB`|Chưa rà|—|—|—|—|
|`study/main/main/shrj.js`|`shrj`|Chưa rà|—|—|—|—|
|`study/main/main/smYq.js`|`smYq`|Chưa rà|—|—|—|—|
|`study/main/main/sp3z.js`|`sp3z`|Chưa rà|—|—|—|—|
|`study/main/main/spQ0.js`|`spQ0`|Chưa rà|—|—|—|—|
|`study/main/main/spuD.js`|`spuD`|Chưa rà|—|—|—|—|
|`study/main/main/ssGk.js`|`ssGk`|Chưa rà|—|—|—|—|
|`study/main/main/stHK.js`|`stHK`|Chưa rà|—|—|—|—|
|`study/main/main/suu3.js`|`suu3`|Chưa rà|—|—|—|—|
|`study/main/main/sv2S.js`|`sv2S`|Chưa rà|—|—|—|—|
|`study/main/main/swpq.js`|`swpq`|Chưa rà|—|—|—|—|
|`study/main/main/t+mt.js`|`t+mt`|Chưa rà|—|—|—|—|
|`study/main/main/tB16.js`|`tB16`|Chưa rà|—|—|—|—|
|`study/main/main/tG6E.js`|`tG6E`|Đã đọc hết JS|[internal/desktop/multiwin.go](internal/desktop/multiwin.go)|—|[1](docs/JS-EVIDENCE.md#media-134)|—|
|`study/main/main/tGN0.js`|`tGN0`|Đã đọc đoạn|[internal/desktop/runtime_perf.go](internal/desktop/runtime_perf.go), [internal/desktop/run.go](internal/desktop/run.go), [internal/desktop/single_instance_windows.go](internal/desktop/single_instance_windows.go) +2|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[7](docs/JS-EVIDENCE.md#desktop-83)|—|
|`study/main/main/tGlX.js`|`tGlX`|Chưa rà|—|—|—|—|
|`study/main/main/tMB7.js`|`tMB7`|Chưa rà|—|—|—|—|
|`study/main/main/tN50.js`|`tN50`|Chưa rà|—|—|—|—|
|`study/main/main/tOZL.js`|`tOZL`|Chưa rà|—|—|—|—|
|`study/main/main/tQB5.js`|`tQB5`|Chưa rà|—|—|—|—|
|`study/main/main/tT3J.js`|`tT3J`|Chưa rà|—|—|—|—|
|`study/main/main/tUCv.js`|`tUCv`|Chưa rà|—|—|—|—|
|`study/main/main/tW87.js`|`tW87`|Chưa rà|—|—|—|—|
|`study/main/main/tadb.js`|`tadb`|Chưa rà|—|—|—|—|
|`study/main/main/tbfe.js`|`tbfe`|Chưa rà|—|—|—|—|
|`study/main/main/tdV2.js`|`tdV2`|Đã đọc đoạn|[internal/desktop/message_cards.go](internal/desktop/message_cards.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go), [internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[2](docs/JS-EVIDENCE.md#media-18)|—|
|`study/main/main/teaq.js`|`teaq`|Chưa rà|—|—|—|—|
|`study/main/main/thbk.js`|`thbk`|Chưa rà|—|—|—|—|
|`study/main/main/tiKJ.js`|`tiKJ`|Chưa rà|—|—|—|—|
|`study/main/main/tjgS.js`|`tjgS`|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#sync-61)|—|
|`study/main/main/tkqm.js`|`tkqm`|Chưa rà|—|—|—|—|
|`study/main/main/tlh6.js`|`tlh6`|Chưa rà|—|—|—|—|
|`study/main/main/tw1F.js`|`tw1F`|Chưa rà|—|—|—|—|
|`study/main/main/tyF/.js`|`tyF/`|Chưa rà|—|—|—|—|
|`study/main/main/tyqt.js`|`tyqt`|Chưa rà|—|—|—|—|
|`study/main/main/tz7a.js`|`tz7a`|Chưa rà|—|—|—|—|
|`study/main/main/tzQa.js`|`tzQa`|Chưa rà|—|—|—|—|
|`study/main/main/u1B6.js`|`u1B6`|Chưa rà|—|—|—|—|
|`study/main/main/u3GI.js`|`u3GI`|Chưa rà|—|—|—|—|
|`study/main/main/u7so.js`|`u7so`|Chưa rà|—|—|—|—|
|`study/main/main/u8Dt.js`|`u8Dt`|Chưa rà|—|—|—|—|
|`study/main/main/u8m.js`|`/u8m`|Chưa rà|—|—|—|—|
|`study/main/main/uCqB.js`|`uCqB`|Chưa rà|—|—|—|—|
|`study/main/main/uDA5.js`|`uDA5`|Chưa rà|—|—|—|—|
|`study/main/main/uEye.js`|`uEye`|Chưa rà|—|—|—|—|
|`study/main/main/uGL5.js`|`uGL5`|Chưa rà|—|—|—|—|
|`study/main/main/uGsb.js`|`uGsb`|Chưa rà|—|—|—|—|
|`study/main/main/uGxW.js`|`uGxW`|Chưa rà|—|—|—|—|
|`study/main/main/uKL.js`|`/uKL`|Chưa rà|—|—|—|—|
|`study/main/main/uPFD.js`|`uPFD`|Chưa rà|—|—|—|—|
|`study/main/main/uS0h.js`|`uS0h`|Chưa rà|—|—|—|—|
|`study/main/main/uUJ2.js`|`uUJ2`|Chưa rà|—|—|—|—|
|`study/main/main/uXwI.js`|`uXwI`|Chưa rà|—|—|—|—|
|`study/main/main/uY9E.js`|`uY9E`|Chưa rà|—|—|—|—|
|`study/main/main/uc56.js`|`uc56`|Chưa rà|—|—|—|—|
|`study/main/main/ugmf.js`|`ugmf`|Chưa rà|—|—|—|—|
|`study/main/main/uhyp.js`|`uhyp`|Chưa rà|—|—|—|—|
|`study/main/main/upxf.js`|`upxf`|Chưa rà|—|—|—|—|
|`study/main/main/uz9x.js`|`uz9x`|Chưa rà|—|—|—|—|
|`study/main/main/uzza.js`|`uzza`|Chưa rà|—|—|—|—|
|`study/main/main/v+6i.js`|`v+6i`|Chưa rà|—|—|—|—|
|`study/main/main/v3F4.js`|`v3F4`|Chưa rà|—|—|—|—|
|`study/main/main/vEfZ.js`|`vEfZ`|Chưa rà|—|—|—|—|
|`study/main/main/vFV3.js`|`vFV3`|Chưa rà|—|—|—|—|
|`study/main/main/vGAS.js`|`vGAS`|Chưa rà|—|—|—|—|
|`study/main/main/vI6n.js`|`vI6n`|Chưa rà|—|—|—|—|
|`study/main/main/vKQV.js`|`vKQV`|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#media-43)|—|
|`study/main/main/vLI4.js`|`vLI4`|Chưa rà|—|—|—|—|
|`study/main/main/vOMg.js`|`vOMg`|Chưa rà|—|—|—|—|
|`study/main/main/vQl5.js`|`vQl5`|Chưa rà|—|—|—|—|
|`study/main/main/vVsD.js`|`vVsD`|Chưa rà|—|—|—|—|
|`study/main/main/vaA1.js`|`vaA1`|Chưa rà|—|—|—|—|
|`study/main/main/vcpE.js`|`vcpE`|Chưa rà|—|—|—|—|
|`study/main/main/vij2.js`|`vij2`|Chưa rà|—|—|—|—|
|`study/main/main/vlOe.js`|`vlOe`|Chưa rà|—|—|—|—|
|`study/main/main/vm8v.js`|`vm8v`|Chưa rà|—|—|—|—|
|`study/main/main/vqFq.js`|`vqFq`|Chưa rà|—|—|—|—|
|`study/main/main/vqv6.js`|`vqv6`|Chưa rà|—|—|—|—|
|`study/main/main/vuPs.js`|`vuPs`|Chưa rà|—|—|—|—|
|`study/main/main/vv+d.js`|`vv+d`|Chưa rà|—|—|—|—|
|`study/main/main/vx7K.js`|`vx7K`|Chưa rà|—|—|—|—|
|`study/main/main/w+BW.js`|`w+BW`|Chưa rà|—|—|—|—|
|`study/main/main/w+qe.js`|`w+qe`|Chưa rà|—|—|—|—|
|`study/main/main/w4Em.js`|`w4Em`|Chưa rà|—|—|—|—|
|`study/main/main/w65a.js`|`w65a`|Chưa rà|—|—|—|—|
|`study/main/main/w7YG.js`|`w7YG`|Chưa rà|—|—|—|—|
|`study/main/main/wC+q.js`|`wC+q`|Chưa rà|—|—|—|—|
|`study/main/main/wDZU.js`|`wDZU`|Chưa rà|—|—|—|—|
|`study/main/main/wE6v.js`|`wE6v`|Chưa rà|—|—|—|—|
|`study/main/main/wH4e.js`|`wH4e`|Chưa rà|—|—|—|—|
|`study/main/main/wJg7.js`|`wJg7`|Chưa rà|—|—|—|—|
|`study/main/main/wOUG.js`|`wOUG`|Chưa rà|—|—|—|—|
|`study/main/main/wPi9.js`|`wPi9`|Chưa rà|—|—|—|—|
|`study/main/main/wQk9.js`|`wQk9`|Chưa rà|—|—|—|—|
|`study/main/main/wZgz.js`|`wZgz`|Chưa rà|—|—|—|—|
|`study/main/main/wa6b.js`|`wa6b`|Chưa rà|—|—|—|—|
|`study/main/main/wb9o.js`|`wb9o`|Chưa rà|—|—|—|—|
|`study/main/main/wbyO.js`|`wbyO`|Chưa rà|—|—|—|—|
|`study/main/main/wd/R.js`|`wd/R`|Chưa rà|—|—|—|—|
|`study/main/main/weDm.js`|`weDm`|Chưa rà|—|—|—|—|
|`study/main/main/wf1C.js`|`wf1C`|Chưa rà|—|—|—|—|
|`study/main/main/wgn/.js`|`wgn/`|Chưa rà|—|—|—|—|
|`study/main/main/wjUw.js`|`wjUw`|Chưa rà|—|—|—|—|
|`study/main/main/wlki.js`|`wlki`|Chưa rà|—|—|—|—|
|`study/main/main/wnmJ.js`|`wnmJ`|Chưa rà|—|—|—|—|
|`study/main/main/woEG.js`|`woEG`|Chưa rà|—|—|—|—|
|`study/main/main/woLD.js`|`woLD`|Chưa rà|—|—|—|—|
|`study/main/main/wpAK.js`|`wpAK`|Chưa rà|—|—|—|—|
|`study/main/main/wq09.js`|`wq09`|Chưa rà|—|—|—|—|
|`study/main/main/wti/.js`|`wti/`|Chưa rà|—|—|—|—|
|`study/main/main/wudS.js`|`wudS`|Chưa rà|—|—|—|—|
|`study/main/main/wwNE.js`|`wwNE`|Chưa rà|—|—|—|—|
|`study/main/main/wwx5.js`|`wwx5`|Chưa rà|—|—|—|—|
|`study/main/main/wxP5.js`|`wxP5`|Chưa rà|—|—|—|—|
|`study/main/main/wxPg.js`|`wxPg`|Chưa rà|—|—|—|—|
|`study/main/main/wyyi.js`|`wyyi`|Chưa rà|—|—|—|—|
|`study/main/main/x5b+.js`|`x5b+`|Chưa rà|—|—|—|—|
|`study/main/main/x6di.js`|`x6di`|Chưa rà|—|—|—|—|
|`study/main/main/x6pH.js`|`x6pH`|Chưa rà|—|—|—|—|
|`study/main/main/x7vS.js`|`x7vS`|Chưa rà|—|—|—|—|
|`study/main/main/xBZi.js`|`xBZi`|Chưa rà|—|—|—|—|
|`study/main/main/xDBR.js`|`xDBR`|Chưa rà|—|—|—|—|
|`study/main/main/xDWy.js`|`xDWy`|Chưa rà|—|—|—|—|
|`study/main/main/xE0C.js`|`xE0C`|Đã đọc hết JS|[internal/desktop/sticker_suggestion.go](internal/desktop/sticker_suggestion.go)|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[1](docs/JS-EVIDENCE.md#media-41)|—|
|`study/main/main/xHNP.js`|`xHNP`|Chưa rà|—|—|—|—|
|`study/main/main/xI/L.js`|`xI/L`|Chưa rà|—|—|—|—|
|`study/main/main/xM06.js`|`xM06`|Chưa rà|—|—|—|—|
|`study/main/main/xOsE.js`|`xOsE`|Chưa rà|—|—|—|—|
|`study/main/main/xQB0.js`|`xQB0`|Chưa rà|—|—|—|—|
|`study/main/main/xS/Y.js`|`xS/Y`|Chưa rà|—|—|—|—|
|`study/main/main/xWQf.js`|`xWQf`|Chưa rà|—|—|—|—|
|`study/main/main/xZGU.js`|`xZGU`|Chưa rà|—|—|—|—|
|`study/main/main/xhez.js`|`xhez`|Chưa rà|—|—|—|—|
|`study/main/main/xiUK.js`|`xiUK`|Chưa rà|—|—|—|—|
|`study/main/main/xk4V.js`|`xk4V`|Chưa rà|—|—|—|—|
|`study/main/main/xkKp.js`|`xkKp`|Chưa rà|—|—|—|—|
|`study/main/main/xrYK.js`|`xrYK`|Chưa rà|—|—|—|—|
|`study/main/main/xren.js`|`xren`|Chưa rà|—|—|—|—|
|`study/main/main/xs3f.js`|`xs3f`|Chưa rà|—|—|—|—|
|`study/main/main/xsmo.js`|`xsmo`|Chưa rà|—|—|—|—|
|`study/main/main/xwgV.js`|`xwgV`|Chưa rà|—|—|—|—|
|`study/main/main/y/9v.js`|`y/9v`|Chưa rà|—|—|—|—|
|`study/main/main/y1Ha.js`|`y1Ha`|Chưa rà|—|—|—|—|
|`study/main/main/y1pI.js`|`y1pI`|Chưa rà|—|—|—|—|
|`study/main/main/y2BY.js`|`y2BY`|Chưa rà|—|—|—|—|
|`study/main/main/y2c/.js`|`y2c/`|Chưa rà|—|—|—|—|
|`study/main/main/y5o0.js`|`y5o0`|Chưa rà|—|—|—|—|
|`study/main/main/yBqK.js`|`yBqK`|Chưa rà|—|—|—|—|
|`study/main/main/yESH.js`|`yESH`|Chưa rà|—|—|—|—|
|`study/main/main/yGk4.js`|`yGk4`|Chưa rà|—|—|—|—|
|`study/main/main/yIPx.js`|`yIPx`|Chưa rà|—|—|—|—|
|`study/main/main/yJ/d.js`|`yJ/d`|Chưa rà|—|—|—|—|
|`study/main/main/yL2j.js`|`yL2j`|Chưa rà|—|—|—|—|
|`study/main/main/yPMs.js`|`yPMs`|Chưa rà|—|—|—|—|
|`study/main/main/ySl1.js`|`ySl1`|Chưa rà|—|—|—|—|
|`study/main/main/yUG0.js`|`yUG0`|Chưa rà|—|—|—|—|
|`study/main/main/ydHo.js`|`ydHo`|Chưa rà|—|—|—|—|
|`study/main/main/yevd.js`|`yevd`|Rỗng|—|—|—|—|
|`study/main/main/ygl6.js`|`ygl6`|Chưa rà|—|—|—|—|
|`study/main/main/yi2h.js`|`yi2h`|Chưa rà|—|—|—|—|
|`study/main/main/yiHG.js`|`yiHG`|Chưa rà|—|—|—|—|
|`study/main/main/yjQn.js`|`yjQn`|Chưa rà|—|—|—|—|
|`study/main/main/yn/z.js`|`yn/z`|Chưa rà|—|—|—|—|
|`study/main/main/yoRg.js`|`yoRg`|Chưa rà|—|—|—|—|
|`study/main/main/yspg.js`|`yspg`|Chưa rà|—|—|—|—|
|`study/main/main/ywxf.js`|`ywxf`|Chưa rà|—|—|—|—|
|`study/main/main/yyar.js`|`yyar`|Chưa rà|—|—|—|—|
|`study/main/main/yzvR.js`|`yzvR`|Đã đọc đoạn|[internal/desktop/sticker_suggestion.go](internal/desktop/sticker_suggestion.go)|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|[1](docs/JS-EVIDENCE.md#media-39)|—|
|`study/main/main/z+cp.js`|`z+cp`|Chưa rà|—|—|—|—|
|`study/main/main/z0W2.js`|`z0W2`|Chưa rà|—|—|—|—|
|`study/main/main/z1FC.js`|`z1FC`|Chưa rà|—|—|—|—|
|`study/main/main/z3Vd.js`|`z3Vd`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/main/zBJ4.js`|`zBJ4`|Chưa rà|—|—|—|—|
|`study/main/main/zCWU.js`|`zCWU`|Chưa rà|—|—|—|—|
|`study/main/main/zDI/.js`|`zDI/`|Chưa rà|—|—|—|—|
|`study/main/main/zFSh.js`|`zFSh`|Chưa rà|—|—|—|—|
|`study/main/main/zG0N.js`|`zG0N`|Chưa rà|—|—|—|—|
|`study/main/main/zHGf.js`|`zHGf`|Chưa rà|—|—|—|—|
|`study/main/main/zIz5.js`|`zIz5`|Chưa rà|—|—|—|—|
|`study/main/main/zJ3C.js`|`zJ3C`|Chưa rà|—|—|—|—|
|`study/main/main/zNa/.js`|`zNa/`|Chưa rà|—|—|—|—|
|`study/main/main/zOKq.js`|`zOKq`|Chưa rà|—|—|—|—|
|`study/main/main/zOht.js`|`zOht`|Chưa rà|—|—|—|—|
|`study/main/main/zRF1.js`|`zRF1`|Chưa rà|—|—|—|—|
|`study/main/main/zSpu.js`|`zSpu`|Chưa rà|—|—|—|—|
|`study/main/main/zW0p.js`|`zW0p`|Chưa rà|—|—|—|—|
|`study/main/main/zYur.js`|`zYur`|Chưa rà|—|—|—|—|
|`study/main/main/zbeE.js`|`zbeE`|Chưa rà|—|—|—|—|
|`study/main/main/zcRy.js`|`zcRy`|Chưa rà|—|—|—|—|
|`study/main/main/zcZF.js`|`zcZF`|Chưa rà|—|—|—|—|
|`study/main/main/zeLT.js`|`zeLT`|Chưa rà|—|—|—|—|
|`study/main/main/zheM.js`|`zheM`|Chưa rà|—|—|—|—|
|`study/main/main/zk60.js`|`zk60`|Chưa rà|—|—|—|—|
|`study/main/main/zm+Q.js`|`zm+Q`|Chưa rà|—|—|—|—|
|`study/main/main/zoYe.js`|`zoYe`|Chưa rà|—|—|—|—|
|`study/main/main/zw3Q.js`|`zw3Q`|Chưa rà|—|—|—|—|
|`study/main/main/zwAV.js`|`zwAV`|Chưa rà|—|—|—|—|
|`study/main/main/zx6S.js`|`zx6S`|Chưa rà|—|—|—|—|
|`study/main/main/zyBB.js`|`zyBB`|Chưa rà|—|—|—|—|

### Webpack migration

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/migration/++DX.js`|`++DX`|Chưa rà|—|—|—|—|
|`study/main/migration/+bpH.js`|`+bpH`|Chưa rà|—|—|—|—|
|`study/main/migration/+oe+.js`|`+oe+`|Chưa rà|—|—|—|—|
|`study/main/migration/+v1w.js`|`+v1w`|Chưa rà|—|—|—|—|
|`study/main/migration/+ypH.js`|`+ypH`|Chưa rà|—|—|—|—|
|`study/main/migration/01QI.js`|`01QI`|Chưa rà|—|—|—|—|
|`study/main/migration/0ILG.js`|`0ILG`|Chưa rà|—|—|—|—|
|`study/main/migration/0J5m.js`|`0J5m`|Chưa rà|—|—|—|—|
|`study/main/migration/0K3V.js`|`0K3V`|Chưa rà|—|—|—|—|
|`study/main/migration/0MlU.js`|`0MlU`|Chưa rà|—|—|—|—|
|`study/main/migration/0p4.js`|`/0p4`|Chưa rà|—|—|—|—|
|`study/main/migration/128V.js`|`128V`|Chưa rà|—|—|—|—|
|`study/main/migration/14cR.js`|`14cR`|Chưa rà|—|—|—|—|
|`study/main/migration/1Ce+.js`|`1Ce+`|Chưa rà|—|—|—|—|
|`study/main/migration/1bAp.js`|`1bAp`|Chưa rà|—|—|—|—|
|`study/main/migration/1jOq.js`|`1jOq`|Chưa rà|—|—|—|—|
|`study/main/migration/20K7.js`|`20K7`|Chưa rà|—|—|—|—|
|`study/main/migration/21+H.js`|`21+H`|Chưa rà|—|—|—|—|
|`study/main/migration/23r2.js`|`23r2`|Chưa rà|—|—|—|—|
|`study/main/migration/2CPU.js`|`2CPU`|Chưa rà|—|—|—|—|
|`study/main/migration/2DWE.js`|`2DWE`|Chưa rà|—|—|—|—|
|`study/main/migration/2LKJ.js`|`2LKJ`|Chưa rà|—|—|—|—|
|`study/main/migration/2X0m.js`|`2X0m`|Chưa rà|—|—|—|—|
|`study/main/migration/2Y26.js`|`2Y26`|Chưa rà|—|—|—|—|
|`study/main/migration/2ZVj.js`|`2ZVj`|Chưa rà|—|—|—|—|
|`study/main/migration/2lSo.js`|`2lSo`|Chưa rà|—|—|—|—|
|`study/main/migration/2vBO.js`|`2vBO`|Chưa rà|—|—|—|—|
|`study/main/migration/2xh+.js`|`2xh+`|Chưa rà|—|—|—|—|
|`study/main/migration/3/zD.js`|`3/zD`|Chưa rà|—|—|—|—|
|`study/main/migration/3aC2.js`|`3aC2`|Chưa rà|—|—|—|—|
|`study/main/migration/3egv.js`|`3egv`|Chưa rà|—|—|—|—|
|`study/main/migration/3jWV.js`|`3jWV`|Chưa rà|—|—|—|—|
|`study/main/migration/3yyI.js`|`3yyI`|Chưa rà|—|—|—|—|
|`study/main/migration/4MXQ.js`|`4MXQ`|Chưa rà|—|—|—|—|
|`study/main/migration/4Ng7.js`|`4Ng7`|Chưa rà|—|—|—|—|
|`study/main/migration/4Nnr.js`|`4Nnr`|Chưa rà|—|—|—|—|
|`study/main/migration/4UAn.js`|`4UAn`|Chưa rà|—|—|—|—|
|`study/main/migration/4aTI.js`|`4aTI`|Chưa rà|—|—|—|—|
|`study/main/migration/4gu/.js`|`4gu/`|Chưa rà|—|—|—|—|
|`study/main/migration/4nQL.js`|`4nQL`|Chưa rà|—|—|—|—|
|`study/main/migration/4u4X.js`|`4u4X`|Chưa rà|—|—|—|—|
|`study/main/migration/5CD3.js`|`5CD3`|Chưa rà|—|—|—|—|
|`study/main/migration/5FGm.js`|`5FGm`|Chưa rà|—|—|—|—|
|`study/main/migration/5Lcj.js`|`5Lcj`|Chưa rà|—|—|—|—|
|`study/main/migration/5VbW.js`|`5VbW`|Chưa rà|—|—|—|—|
|`study/main/migration/5WRQ.js`|`5WRQ`|Chưa rà|—|—|—|—|
|`study/main/migration/5Z56.js`|`5Z56`|Chưa rà|—|—|—|—|
|`study/main/migration/5qNt.js`|`5qNt`|Chưa rà|—|—|—|—|
|`study/main/migration/5wAm.js`|`5wAm`|Chưa rà|—|—|—|—|
|`study/main/migration/6CuU.js`|`6CuU`|Chưa rà|—|—|—|—|
|`study/main/migration/6Jqm.js`|`6Jqm`|Chưa rà|—|—|—|—|
|`study/main/migration/6cSt.js`|`6cSt`|Chưa rà|—|—|—|—|
|`study/main/migration/6i1E.js`|`6i1E`|Chưa rà|—|—|—|—|
|`study/main/migration/6sNl.js`|`6sNl`|Chưa rà|—|—|—|—|
|`study/main/migration/7BEM.js`|`7BEM`|Chưa rà|—|—|—|—|
|`study/main/migration/7C8f.js`|`7C8f`|Chưa rà|—|—|—|—|
|`study/main/migration/7G0M.js`|`7G0M`|Chưa rà|—|—|—|—|
|`study/main/migration/7Ne3.js`|`7Ne3`|Chưa rà|—|—|—|—|
|`study/main/migration/7ONp.js`|`7ONp`|Chưa rà|—|—|—|—|
|`study/main/migration/7WL4.js`|`7WL4`|Chưa rà|—|—|—|—|
|`study/main/migration/7a1n.js`|`7a1n`|Chưa rà|—|—|—|—|
|`study/main/migration/88j+.js`|`88j+`|Chưa rà|—|—|—|—|
|`study/main/migration/8Ml0.js`|`8Ml0`|Chưa rà|—|—|—|—|
|`study/main/migration/8rBd.js`|`8rBd`|Chưa rà|—|—|—|—|
|`study/main/migration/90AE.js`|`90AE`|Chưa rà|—|—|—|—|
|`study/main/migration/9IBd.js`|`9IBd`|Chưa rà|—|—|—|—|
|`study/main/migration/9O0R.js`|`9O0R`|Chưa rà|—|—|—|—|
|`study/main/migration/9V4/.js`|`9V4/`|Chưa rà|—|—|—|—|
|`study/main/migration/9Xyn.js`|`9Xyn`|Chưa rà|—|—|—|—|
|`study/main/migration/9aqZ.js`|`9aqZ`|Chưa rà|—|—|—|—|
|`study/main/migration/9sgf.js`|`9sgf`|Chưa rà|—|—|—|—|
|`study/main/migration/9wsR.js`|`9wsR`|Chưa rà|—|—|—|—|
|`study/main/migration/A9aV.js`|`A9aV`|Chưa rà|—|—|—|—|
|`study/main/migration/AJMc.js`|`AJMc`|Chưa rà|—|—|—|—|
|`study/main/migration/AJmJ.js`|`AJmJ`|Chưa rà|—|—|—|—|
|`study/main/migration/AZz7.js`|`AZz7`|Chưa rà|—|—|—|—|
|`study/main/migration/AkcA.js`|`AkcA`|Chưa rà|—|—|—|—|
|`study/main/migration/B/aH.js`|`B/aH`|Chưa rà|—|—|—|—|
|`study/main/migration/B0iT.js`|`B0iT`|Chưa rà|—|—|—|—|
|`study/main/migration/B7ZX.js`|`B7ZX`|Chưa rà|—|—|—|—|
|`study/main/migration/BeHJ.js`|`BeHJ`|Chưa rà|—|—|—|—|
|`study/main/migration/BoNM.js`|`BoNM`|Chưa rà|—|—|—|—|
|`study/main/migration/C/Cv.js`|`C/Cv`|Chưa rà|—|—|—|—|
|`study/main/migration/C1yD.js`|`C1yD`|Chưa rà|—|—|—|—|
|`study/main/migration/CAh.js`|`/CAh`|Chưa rà|—|—|—|—|
|`study/main/migration/CMMN.js`|`CMMN`|Chưa rà|—|—|—|—|
|`study/main/migration/CNzg.js`|`CNzg`|Chưa rà|—|—|—|—|
|`study/main/migration/CT8L.js`|`CT8L`|Chưa rà|—|—|—|—|
|`study/main/migration/CaN7.js`|`CaN7`|Chưa rà|—|—|—|—|
|`study/main/migration/Cei/.js`|`Cei/`|Chưa rà|—|—|—|—|
|`study/main/migration/CgVK.js`|`CgVK`|Chưa rà|—|—|—|—|
|`study/main/migration/CzQO.js`|`CzQO`|Chưa rà|—|—|—|—|
|`study/main/migration/D05a.js`|`D05a`|Chưa rà|—|—|—|—|
|`study/main/migration/D6Dq.js`|`D6Dq`|Chưa rà|—|—|—|—|
|`study/main/migration/DAxx.js`|`DAxx`|Chưa rà|—|—|—|—|
|`study/main/migration/DOut.js`|`DOut`|Chưa rà|—|—|—|—|
|`study/main/migration/DY6d.js`|`DY6d`|Chưa rà|—|—|—|—|
|`study/main/migration/DadK.js`|`DadK`|Chưa rà|—|—|—|—|
|`study/main/migration/DfAL.js`|`DfAL`|Chưa rà|—|—|—|—|
|`study/main/migration/Dozp.js`|`Dozp`|Chưa rà|—|—|—|—|
|`study/main/migration/DrZH.js`|`DrZH`|Chưa rà|—|—|—|—|
|`study/main/migration/EL+l.js`|`EL+l`|Chưa rà|—|—|—|—|
|`study/main/migration/EhhY.js`|`EhhY`|Chưa rà|—|—|—|—|
|`study/main/migration/Eisa.js`|`Eisa`|Chưa rà|—|—|—|—|
|`study/main/migration/Es3m.js`|`Es3m`|Chưa rà|—|—|—|—|
|`study/main/migration/FAFm.js`|`FAFm`|Chưa rà|—|—|—|—|
|`study/main/migration/FMKJ.js`|`FMKJ`|Chưa rà|—|—|—|—|
|`study/main/migration/FQX0.js`|`FQX0`|Chưa rà|—|—|—|—|
|`study/main/migration/Fba/.js`|`Fba/`|Chưa rà|—|—|—|—|
|`study/main/migration/FdZK.js`|`FdZK`|Chưa rà|—|—|—|—|
|`study/main/migration/G5d0.js`|`G5d0`|Chưa rà|—|—|—|—|
|`study/main/migration/G8qQ.js`|`G8qQ`|Chưa rà|—|—|—|—|
|`study/main/migration/GHnx.js`|`GHnx`|Chưa rà|—|—|—|—|
|`study/main/migration/GhXk.js`|`GhXk`|Chưa rà|—|—|—|—|
|`study/main/migration/Gpy1.js`|`Gpy1`|Chưa rà|—|—|—|—|
|`study/main/migration/GwQQ.js`|`GwQQ`|Chưa rà|—|—|—|—|
|`study/main/migration/HEcb.js`|`HEcb`|Chưa rà|—|—|—|—|
|`study/main/migration/HR1f.js`|`HR1f`|Chưa rà|—|—|—|—|
|`study/main/migration/HcOx.js`|`HcOx`|Chưa rà|—|—|—|—|
|`study/main/migration/I++M.js`|`I++M`|Chưa rà|—|—|—|—|
|`study/main/migration/I2ZF.js`|`I2ZF`|Chưa rà|—|—|—|—|
|`study/main/migration/IUBu.js`|`IUBu`|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-9)|—|
|`study/main/migration/JB9/.js`|`JB9/`|Chưa rà|—|—|—|—|
|`study/main/migration/JJ8X.js`|`JJ8X`|Chưa rà|—|—|—|—|
|`study/main/migration/JT5d.js`|`JT5d`|Chưa rà|—|—|—|—|
|`study/main/migration/Jlrq.js`|`Jlrq`|Chưa rà|—|—|—|—|
|`study/main/migration/JwZZ.js`|`JwZZ`|Chưa rà|—|—|—|—|
|`study/main/migration/KBm5.js`|`KBm5`|Chưa rà|—|—|—|—|
|`study/main/migration/KC1c.js`|`KC1c`|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#migration-12)|—|
|`study/main/migration/KEll.js`|`KEll`|Chưa rà|—|—|—|—|
|`study/main/migration/KJ+J.js`|`KJ+J`|Chưa rà|—|—|—|—|
|`study/main/migration/KNc0.js`|`KNc0`|Chưa rà|—|—|—|—|
|`study/main/migration/KRcn.js`|`KRcn`|Chưa rà|—|—|—|—|
|`study/main/migration/KjYM.js`|`KjYM`|Chưa rà|—|—|—|—|
|`study/main/migration/Ksa2.js`|`Ksa2`|Chưa rà|—|—|—|—|
|`study/main/migration/L7Lv.js`|`L7Lv`|Chưa rà|—|—|—|—|
|`study/main/migration/LHp5.js`|`LHp5`|Chưa rà|—|—|—|—|
|`study/main/migration/LLgs.js`|`LLgs`|Chưa rà|—|—|—|—|
|`study/main/migration/LhK0.js`|`LhK0`|Chưa rà|—|—|—|—|
|`study/main/migration/M0qH.js`|`M0qH`|Chưa rà|—|—|—|—|
|`study/main/migration/M2TY.js`|`M2TY`|Chưa rà|—|—|—|—|
|`study/main/migration/M55t.js`|`M55t`|Chưa rà|—|—|—|—|
|`study/main/migration/ME8x.js`|`ME8x`|Chưa rà|—|—|—|—|
|`study/main/migration/MLNk.js`|`MLNk`|Chưa rà|—|—|—|—|
|`study/main/migration/MmS8.js`|`MmS8`|Chưa rà|—|—|—|—|
|`study/main/migration/NLsH.js`|`NLsH`|Chưa rà|—|—|—|—|
|`study/main/migration/Negr.js`|`Negr`|Chưa rà|—|—|—|—|
|`study/main/migration/NjZq.js`|`NjZq`|Chưa rà|—|—|—|—|
|`study/main/migration/NkYg.js`|`NkYg`|Chưa rà|—|—|—|—|
|`study/main/migration/O2Of.js`|`O2Of`|Chưa rà|—|—|—|—|
|`study/main/migration/OCs9.js`|`OCs9`|Chưa rà|—|—|—|—|
|`study/main/migration/OO8C.js`|`OO8C`|Chưa rà|—|—|—|—|
|`study/main/migration/OQP.js`|`/OQP`|Chưa rà|—|—|—|—|
|`study/main/migration/Ocsb.js`|`Ocsb`|Chưa rà|—|—|—|—|
|`study/main/migration/OfGl.js`|`OfGl`|Chưa rà|—|—|—|—|
|`study/main/migration/OlEr.js`|`OlEr`|Chưa rà|—|—|—|—|
|`study/main/migration/OnFH.js`|`OnFH`|Chưa rà|—|—|—|—|
|`study/main/migration/P5OD.js`|`P5OD`|Chưa rà|—|—|—|—|
|`study/main/migration/P7XM.js`|`P7XM`|Chưa rà|—|—|—|—|
|`study/main/migration/PBHk.js`|`PBHk`|Chưa rà|—|—|—|—|
|`study/main/migration/PJMN.js`|`PJMN`|Chưa rà|—|—|—|—|
|`study/main/migration/PLj1.js`|`PLj1`|Chưa rà|—|—|—|—|
|`study/main/migration/PQ6H.js`|`PQ6H`|Chưa rà|—|—|—|—|
|`study/main/migration/PaKp.js`|`PaKp`|Chưa rà|—|—|—|—|
|`study/main/migration/PmM3.js`|`PmM3`|Chưa rà|—|—|—|—|
|`study/main/migration/Q+z3.js`|`Q+z3`|Chưa rà|—|—|—|—|
|`study/main/migration/Q6LI.js`|`Q6LI`|Chưa rà|—|—|—|—|
|`study/main/migration/Qpln.js`|`Qpln`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-14)|—|
|`study/main/migration/Qs3B.js`|`Qs3B`|Chưa rà|—|—|—|—|
|`study/main/migration/Qswa.js`|`Qswa`|Chưa rà|—|—|—|—|
|`study/main/migration/Qu/n.js`|`Qu/n`|Chưa rà|—|—|—|—|
|`study/main/migration/RAbO.js`|`RAbO`|Chưa rà|—|—|—|—|
|`study/main/migration/RSpE.js`|`RSpE`|Chưa rà|—|—|—|—|
|`study/main/migration/RUFQ.js`|`RUFQ`|Chưa rà|—|—|—|—|
|`study/main/migration/RYgg.js`|`RYgg`|Chưa rà|—|—|—|—|
|`study/main/migration/Rlqv.js`|`Rlqv`|Chưa rà|—|—|—|—|
|`study/main/migration/RnBS.js`|`RnBS`|Chưa rà|—|—|—|—|
|`study/main/migration/RxAc.js`|`RxAc`|Chưa rà|—|—|—|—|
|`study/main/migration/S5Wl.js`|`S5Wl`|Chưa rà|—|—|—|—|
|`study/main/migration/SMVp.js`|`SMVp`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/migration/SYHD.js`|`SYHD`|Chưa rà|—|—|—|—|
|`study/main/migration/Stgp.js`|`Stgp`|Chưa rà|—|—|—|—|
|`study/main/migration/TCI8.js`|`TCI8`|Chưa rà|—|—|—|—|
|`study/main/migration/TF3C.js`|`TF3C`|Chưa rà|—|—|—|—|
|`study/main/migration/ThTW.js`|`ThTW`|Chưa rà|—|—|—|—|
|`study/main/migration/Tp0g.js`|`Tp0g`|Chưa rà|—|—|—|—|
|`study/main/migration/TuBq.js`|`TuBq`|Chưa rà|—|—|—|—|
|`study/main/migration/TulE.js`|`TulE`|Chưa rà|—|—|—|—|
|`study/main/migration/TvSv.js`|`TvSv`|Chưa rà|—|—|—|—|
|`study/main/migration/U9cI.js`|`U9cI`|Chưa rà|—|—|—|—|
|`study/main/migration/UthW.js`|`UthW`|Chưa rà|—|—|—|—|
|`study/main/migration/V/9d.js`|`V/9d`|Chưa rà|—|—|—|—|
|`study/main/migration/V/gh.js`|`V/gh`|Chưa rà|—|—|—|—|
|`study/main/migration/V1e.js`|`/V1e`|Chưa rà|—|—|—|—|
|`study/main/migration/VQZP.js`|`VQZP`|Chưa rà|—|—|—|—|
|`study/main/migration/VmuJ.js`|`VmuJ`|Chưa rà|—|—|—|—|
|`study/main/migration/VsLK.js`|`VsLK`|Chưa rà|—|—|—|—|
|`study/main/migration/WHLT.js`|`WHLT`|Chưa rà|—|—|—|—|
|`study/main/migration/WHjd.js`|`WHjd`|Chưa rà|—|—|—|—|
|`study/main/migration/WKFt.js`|`WKFt`|Chưa rà|—|—|—|—|
|`study/main/migration/WPNs.js`|`WPNs`|Chưa rà|—|—|—|—|
|`study/main/migration/WUfm.js`|`WUfm`|Chưa rà|—|—|—|—|
|`study/main/migration/WlON.js`|`WlON`|Chưa rà|—|—|—|—|
|`study/main/migration/WlaI.js`|`WlaI`|Chưa rà|—|—|—|—|
|`study/main/migration/Wn1/.js`|`Wn1/`|Chưa rà|—|—|—|—|
|`study/main/migration/WosZ.js`|`WosZ`|Chưa rà|—|—|—|—|
|`study/main/migration/XB6V.js`|`XB6V`|Chưa rà|—|—|—|—|
|`study/main/migration/XD9Q.js`|`XD9Q`|Chưa rà|—|—|—|—|
|`study/main/migration/XKXC.js`|`XKXC`|Chưa rà|—|—|—|—|
|`study/main/migration/XMvv.js`|`XMvv`|Chưa rà|—|—|—|—|
|`study/main/migration/XdWb.js`|`XdWb`|Chưa rà|—|—|—|—|
|`study/main/migration/Xk0L.js`|`Xk0L`|Chưa rà|—|—|—|—|
|`study/main/migration/Xkum.js`|`Xkum`|Chưa rà|—|—|—|—|
|`study/main/migration/XnP8.js`|`XnP8`|Chưa rà|—|—|—|—|
|`study/main/migration/Y6nd.js`|`Y6nd`|Chưa rà|—|—|—|—|
|`study/main/migration/YLEV.js`|`YLEV`|Chưa rà|—|—|—|—|
|`study/main/migration/YeLo.js`|`YeLo`|Chưa rà|—|—|—|—|
|`study/main/migration/Ym2y.js`|`Ym2y`|Chưa rà|—|—|—|—|
|`study/main/migration/YuTi.js`|`YuTi`|Chưa rà|—|—|—|—|
|`study/main/migration/ZC5O.js`|`ZC5O`|Chưa rà|—|—|—|—|
|`study/main/migration/ZG3m.js`|`ZG3m`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-10)|—|
|`study/main/migration/ZS7o.js`|`ZS7o`|Chưa rà|—|—|—|—|
|`study/main/migration/ZUCT.js`|`ZUCT`|Chưa rà|—|—|—|—|
|`study/main/migration/a9ph.js`|`a9ph`|Chưa rà|—|—|—|—|
|`study/main/migration/aDNc.js`|`aDNc`|Chưa rà|—|—|—|—|
|`study/main/migration/aGTv.js`|`aGTv`|Chưa rà|—|—|—|—|
|`study/main/migration/aNJV.js`|`aNJV`|Chưa rà|—|—|—|—|
|`study/main/migration/aTK+.js`|`aTK+`|Chưa rà|—|—|—|—|
|`study/main/migration/aUsF.js`|`aUsF`|Chưa rà|—|—|—|—|
|`study/main/migration/aYk2.js`|`aYk2`|Chưa rà|—|—|—|—|
|`study/main/migration/ajHx.js`|`ajHx`|Chưa rà|—|—|—|—|
|`study/main/migration/ascj.js`|`ascj`|Chưa rà|—|—|—|—|
|`study/main/migration/bF6G.js`|`bF6G`|Chưa rà|—|—|—|—|
|`study/main/migration/birp.js`|`birp`|Chưa rà|—|—|—|—|
|`study/main/migration/bpjh.js`|`bpjh`|Chưa rà|—|—|—|—|
|`study/main/migration/bqdI.js`|`bqdI`|Chưa rà|—|—|—|—|
|`study/main/migration/bqz/.js`|`bqz/`|Chưa rà|—|—|—|—|
|`study/main/migration/bzos.js`|`bzos`|Chưa rà|—|—|—|—|
|`study/main/migration/c21q.js`|`c21q`|Chưa rà|—|—|—|—|
|`study/main/migration/cIbA.js`|`cIbA`|Chưa rà|—|—|—|—|
|`study/main/migration/cLPV.js`|`cLPV`|Chưa rà|—|—|—|—|
|`study/main/migration/cdVy.js`|`cdVy`|Chưa rà|—|—|—|—|
|`study/main/migration/cfAG.js`|`cfAG`|Chưa rà|—|—|—|—|
|`study/main/migration/cuh1.js`|`cuh1`|Chưa rà|—|—|—|—|
|`study/main/migration/ddfm.js`|`ddfm`|Chưa rà|—|—|—|—|
|`study/main/migration/deobfuscated.js`|—|Chưa rà|—|—|—|—|
|`study/main/migration/egyx.js`|`egyx`|Chưa rà|—|—|—|—|
|`study/main/migration/f2iV.js`|`f2iV`|Chưa rà|—|—|—|—|
|`study/main/migration/f3lG.js`|`f3lG`|Chưa rà|—|—|—|—|
|`study/main/migration/fMdM.js`|`fMdM`|Chưa rà|—|—|—|—|
|`study/main/migration/fPfv.js`|`fPfv`|Chưa rà|—|—|—|—|
|`study/main/migration/fkoK.js`|`fkoK`|Chưa rà|—|—|—|—|
|`study/main/migration/fsQs.js`|`fsQs`|Chưa rà|—|—|—|—|
|`study/main/migration/g+8e.js`|`g+8e`|Chưa rà|—|—|—|—|
|`study/main/migration/g4iU.js`|`g4iU`|Chưa rà|—|—|—|—|
|`study/main/migration/g74s.js`|`g74s`|Chưa rà|—|—|—|—|
|`study/main/migration/gLwZ.js`|`gLwZ`|Chưa rà|—|—|—|—|
|`study/main/migration/gPyz.js`|`gPyz`|Chưa rà|—|—|—|—|
|`study/main/migration/gXnL.js`|`gXnL`|Chưa rà|—|—|—|—|
|`study/main/migration/gmWB.js`|`gmWB`|Chưa rà|—|—|—|—|
|`study/main/migration/hHSr.js`|`hHSr`|Chưa rà|—|—|—|—|
|`study/main/migration/hOFJ.js`|`hOFJ`|Chưa rà|—|—|—|—|
|`study/main/migration/hU+V.js`|`hU+V`|Chưa rà|—|—|—|—|
|`study/main/migration/hj6s.js`|`hj6s`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-13)|—|
|`study/main/migration/hsid.js`|`hsid`|Chưa rà|—|—|—|—|
|`study/main/migration/htfN.js`|`htfN`|Chưa rà|—|—|—|—|
|`study/main/migration/hwpZ.js`|`hwpZ`|Chưa rà|—|—|—|—|
|`study/main/migration/hxO.js`|`/hxO`|Chưa rà|—|—|—|—|
|`study/main/migration/iOlg.js`|`iOlg`|Chưa rà|—|—|—|—|
|`study/main/migration/icBU.js`|`icBU`|Chưa rà|—|—|—|—|
|`study/main/migration/igW/.js`|`igW/`|Chưa rà|—|—|—|—|
|`study/main/migration/inJM.js`|`inJM`|Chưa rà|—|—|—|—|
|`study/main/migration/index.js`|`3`|Đã đọc hết JS|[internal/desktop/run.go](internal/desktop/run.go), [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-2)|—|
|`study/main/migration/isqf.js`|`isqf`|Chưa rà|—|—|—|—|
|`study/main/migration/jBmD.js`|`jBmD`|Chưa rà|—|—|—|—|
|`study/main/migration/jDHv.js`|`jDHv`|Chưa rà|—|—|—|—|
|`study/main/migration/jGO8.js`|`jGO8`|Chưa rà|—|—|—|—|
|`study/main/migration/jK02.js`|`jK02`|Chưa rà|—|—|—|—|
|`study/main/migration/jMmK.js`|`jMmK`|Chưa rà|—|—|—|—|
|`study/main/migration/jle/.js`|`jle/`|Chưa rà|—|—|—|—|
|`study/main/migration/juUo.js`|`juUo`|Chưa rà|—|—|—|—|
|`study/main/migration/kAtO.js`|`kAtO`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[5](docs/JS-EVIDENCE.md#migration-3)|—|
|`study/main/migration/kCR7.js`|`kCR7`|Chưa rà|—|—|—|—|
|`study/main/migration/kMlu.js`|`kMlu`|Chưa rà|—|—|—|—|
|`study/main/migration/kRrI.js`|`kRrI`|Chưa rà|—|—|—|—|
|`study/main/migration/kbA8.js`|`kbA8`|Chưa rà|—|—|—|—|
|`study/main/migration/kiQV.js`|`kiQV`|Chưa rà|—|—|—|—|
|`study/main/migration/l49+.js`|`l49+`|Chưa rà|—|—|—|—|
|`study/main/migration/lLtp.js`|`lLtp`|Chưa rà|—|—|—|—|
|`study/main/migration/lPSh.js`|`lPSh`|Chưa rà|—|—|—|—|
|`study/main/migration/lc+2.js`|`lc+2`|Chưa rà|—|—|—|—|
|`study/main/migration/lrmY.js`|`lrmY`|Chưa rà|—|—|—|—|
|`study/main/migration/lrpe.js`|`lrpe`|Chưa rà|—|—|—|—|
|`study/main/migration/m5+h.js`|`m5+h`|Chưa rà|—|—|—|—|
|`study/main/migration/m7LJ.js`|`m7LJ`|Chưa rà|—|—|—|—|
|`study/main/migration/m9PU.js`|`m9PU`|Chưa rà|—|—|—|—|
|`study/main/migration/mNvP.js`|`mNvP`|Chưa rà|—|—|—|—|
|`study/main/migration/mUMT.js`|`mUMT`|Chưa rà|—|—|—|—|
|`study/main/migration/mWoq.js`|`mWoq`|Chưa rà|—|—|—|—|
|`study/main/migration/moCT.js`|`moCT`|Chưa rà|—|—|—|—|
|`study/main/migration/mrdr.js`|`mrdr`|Chưa rà|—|—|—|—|
|`study/main/migration/msIP.js`|`msIP`|Chưa rà|—|—|—|—|
|`study/main/migration/mw/K.js`|`mw/K`|Chưa rà|—|—|—|—|
|`study/main/migration/mx6n.js`|`mx6n`|Chưa rà|—|—|—|—|
|`study/main/migration/nDv2.js`|`nDv2`|Chưa rà|—|—|—|—|
|`study/main/migration/nL81.js`|`nL81`|Chưa rà|—|—|—|—|
|`study/main/migration/nR7o.js`|`nR7o`|Chưa rà|—|—|—|—|
|`study/main/migration/ngh0.js`|`ngh0`|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-11)|—|
|`study/main/migration/ntrT.js`|`ntrT`|Chưa rà|—|—|—|—|
|`study/main/migration/o+6O.js`|`o+6O`|Chưa rà|—|—|—|—|
|`study/main/migration/oEcY.js`|`oEcY`|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#migration-8)|—|
|`study/main/migration/oKM5.js`|`oKM5`|Chưa rà|—|—|—|—|
|`study/main/migration/oXif.js`|`oXif`|Chưa rà|—|—|—|—|
|`study/main/migration/oaIa.js`|`oaIa`|Chưa rà|—|—|—|—|
|`study/main/migration/ob6U.js`|`ob6U`|Chưa rà|—|—|—|—|
|`study/main/migration/ojpJ.js`|`ojpJ`|Chưa rà|—|—|—|—|
|`study/main/migration/okAK.js`|`okAK`|Chưa rà|—|—|—|—|
|`study/main/migration/onxW.js`|`onxW`|Chưa rà|—|—|—|—|
|`study/main/migration/ot/0.js`|`ot/0`|Chưa rà|—|—|—|—|
|`study/main/migration/ou5d.js`|`ou5d`|Chưa rà|—|—|—|—|
|`study/main/migration/owjw.js`|`owjw`|Chưa rà|—|—|—|—|
|`study/main/migration/oyvS.js`|`oyvS`|Chưa rà|—|—|—|—|
|`study/main/migration/oz23.js`|`oz23`|Chưa rà|—|—|—|—|
|`study/main/migration/pAZ0.js`|`pAZ0`|Chưa rà|—|—|—|—|
|`study/main/migration/pF/J.js`|`pF/J`|Chưa rà|—|—|—|—|
|`study/main/migration/pLyX.js`|`pLyX`|Chưa rà|—|—|—|—|
|`study/main/migration/pY1j.js`|`pY1j`|Chưa rà|—|—|—|—|
|`study/main/migration/pjif.js`|`pjif`|Chưa rà|—|—|—|—|
|`study/main/migration/pltu.js`|`pltu`|Chưa rà|—|—|—|—|
|`study/main/migration/qKSY.js`|`qKSY`|Chưa rà|—|—|—|—|
|`study/main/migration/qSUv.js`|`qSUv`|Chưa rà|—|—|—|—|
|`study/main/migration/qkcG.js`|`qkcG`|Chưa rà|—|—|—|—|
|`study/main/migration/rB4H.js`|`rB4H`|Chưa rà|—|—|—|—|
|`study/main/migration/rKPM.js`|`rKPM`|Chưa rà|—|—|—|—|
|`study/main/migration/rKVr.js`|`rKVr`|Chưa rà|—|—|—|—|
|`study/main/migration/rPnE.js`|`rPnE`|Chưa rà|—|—|—|—|
|`study/main/migration/rY0A.js`|`rY0A`|Chưa rà|—|—|—|—|
|`study/main/migration/rfoB.js`|`rfoB`|Chưa rà|—|—|—|—|
|`study/main/migration/rlKW.js`|`rlKW`|Chưa rà|—|—|—|—|
|`study/main/migration/sKSJ.js`|`sKSJ`|Chưa rà|—|—|—|—|
|`study/main/migration/sZU/.js`|`sZU/`|Chưa rà|—|—|—|—|
|`study/main/migration/sd9y.js`|`sd9y`|Chưa rà|—|—|—|—|
|`study/main/migration/sgrp.js`|`sgrp`|Chưa rà|—|—|—|—|
|`study/main/migration/sv2S.js`|`sv2S`|Chưa rà|—|—|—|—|
|`study/main/migration/swpq.js`|`swpq`|Chưa rà|—|—|—|—|
|`study/main/migration/tB16.js`|`tB16`|Chưa rà|—|—|—|—|
|`study/main/migration/tlh6.js`|`tlh6`|Chưa rà|—|—|—|—|
|`study/main/migration/tw1F.js`|`tw1F`|Chưa rà|—|—|—|—|
|`study/main/migration/tyF/.js`|`tyF/`|Chưa rà|—|—|—|—|
|`study/main/migration/u7so.js`|`u7so`|Chưa rà|—|—|—|—|
|`study/main/migration/u8m.js`|`/u8m`|Chưa rà|—|—|—|—|
|`study/main/migration/uCqB.js`|`uCqB`|Chưa rà|—|—|—|—|
|`study/main/migration/uc56.js`|`uc56`|Chưa rà|—|—|—|—|
|`study/main/migration/uhyp.js`|`uhyp`|Chưa rà|—|—|—|—|
|`study/main/migration/vcpE.js`|`vcpE`|Chưa rà|—|—|—|—|
|`study/main/migration/vij2.js`|`vij2`|Chưa rà|—|—|—|—|
|`study/main/migration/vlOe.js`|`vlOe`|Chưa rà|—|—|—|—|
|`study/main/migration/vqFq.js`|`vqFq`|Chưa rà|—|—|—|—|
|`study/main/migration/vv+d.js`|`vv+d`|Chưa rà|—|—|—|—|
|`study/main/migration/wC+q.js`|`wC+q`|Chưa rà|—|—|—|—|

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/main/migration/wb9o.js`|`wb9o`|Chưa rà|—|—|—|—|
|`study/main/migration/wgn/.js`|`wgn/`|Chưa rà|—|—|—|—|
|`study/main/migration/woLD.js`|`woLD`|Chưa rà|—|—|—|—|
|`study/main/migration/wti/.js`|`wti/`|Chưa rà|—|—|—|—|
|`study/main/migration/wwx5.js`|`wwx5`|Chưa rà|—|—|—|—|
|`study/main/migration/wxPg.js`|`wxPg`|Chưa rà|—|—|—|—|
|`study/main/migration/wyyi.js`|`wyyi`|Chưa rà|—|—|—|—|
|`study/main/migration/xOsE.js`|`xOsE`|Chưa rà|—|—|—|—|
|`study/main/migration/xQB0.js`|`xQB0`|Chưa rà|—|—|—|—|
|`study/main/migration/xZGU.js`|`xZGU`|Chưa rà|—|—|—|—|
|`study/main/migration/xk4V.js`|`xk4V`|Chưa rà|—|—|—|—|
|`study/main/migration/xkKp.js`|`xkKp`|Chưa rà|—|—|—|—|
|`study/main/migration/xwgV.js`|`xwgV`|Chưa rà|—|—|—|—|
|`study/main/migration/y/9v.js`|`y/9v`|Chưa rà|—|—|—|—|
|`study/main/migration/y5o0.js`|`y5o0`|Chưa rà|—|—|—|—|
|`study/main/migration/yESH.js`|`yESH`|Chưa rà|—|—|—|—|
|`study/main/migration/yIPx.js`|`yIPx`|Chưa rà|—|—|—|—|
|`study/main/migration/yjQn.js`|`yjQn`|Chưa rà|—|—|—|—|
|`study/main/migration/z0W2.js`|`z0W2`|Chưa rà|—|—|—|—|
|`study/main/migration/zG0N.js`|`zG0N`|Chưa rà|—|—|—|—|
|`study/main/migration/zHGf.js`|`zHGf`|Chưa rà|—|—|—|—|
|`study/main/migration/zJ3C.js`|`zJ3C`|Chưa rà|—|—|—|—|
|`study/main/migration/zNa/.js`|`zNa/`|Chưa rà|—|—|—|—|
|`study/main/migration/zOht.js`|`zOht`|Chưa rà|—|—|—|—|
|`study/main/migration/zRF1.js`|`zRF1`|Chưa rà|—|—|—|—|
|`study/main/migration/zYur.js`|`zYur`|Chưa rà|—|—|—|—|
|`study/main/migration/zcRy.js`|`zcRy`|Chưa rà|—|—|—|—|
|`study/main/migration/zw3Q.js`|`zw3Q`|Chưa rà|—|—|—|—|
|`study/main/migration/zwAV.js`|`zwAV`|Chưa rà|—|—|—|—|
|`study/main/migration/zyBB.js`|`zyBB`|Chưa rà|—|—|—|—|

### Zalo PC 26.12.20

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`study/pc-26.12.20/bootstrap.js`|—|Đã đọc hết JS|[internal/desktop/run.go](internal/desktop/run.go), [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/single_instance_windows.go](internal/desktop/single_instance_windows.go) +1|—|[2](docs/JS-EVIDENCE.md#runtime-2)|—|
|`study/pc-26.12.20/debug-guard.js`|—|Chưa rà|—|—|—|—|
|`study/pc-26.12.20/libs/perf-tracing/runtime.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-5)|—|
|`study/pc-26.12.20/main-dist/0.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-6)|—|
|`study/pc-26.12.20/main-dist/10.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-10)|—|
|`study/pc-26.12.20/main-dist/11.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-11)|—|
|`study/pc-26.12.20/main-dist/12.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-12)|—|
|`study/pc-26.12.20/main-dist/13.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-13)|—|
|`study/pc-26.12.20/main-dist/14.js`|—|Đã đọc hết JS|[internal/storage/volume_windows.go](internal/storage/volume_windows.go), [internal/storage/volume_linux.go](internal/storage/volume_linux.go)|—|[1](docs/JS-EVIDENCE.md#runtime-8)|—|
|`study/pc-26.12.20/main-dist/15.js`|—|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/single_instance_profile.go](internal/desktop/single_instance_profile.go)|—|[2](docs/JS-EVIDENCE.md#cycle31b-27)|—|
|`study/pc-26.12.20/main-dist/9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-9)|—|
|`study/pc-26.12.20/main-dist/compact-app-preload.js`|—|Đã đọc đoạn|[internal/desktop/local_data.go](internal/desktop/local_data.go), [internal/filedialog/folder_picker_windows.go](internal/filedialog/folder_picker_windows.go), [internal/filedialog/picker_linux.go](internal/filedialog/picker_linux.go)|—|[2](docs/JS-EVIDENCE.md#native-2)|—|
|`study/pc-26.12.20/main-dist/compact-app.js`|—|Đã đọc đoạn|[internal/desktop/screenshot_hotkeys_windows.go](internal/desktop/screenshot_hotkeys_windows.go), [internal/desktop/screenshot_hotkeys.go](internal/desktop/screenshot_hotkeys.go)|—|[2](docs/JS-EVIDENCE.md#native-4)|—|
|`study/pc-26.12.20/main-dist/main.js`|—|Đã đọc đoạn|[internal/desktop/popout_chat.go](internal/desktop/popout_chat.go), [internal/desktop/multiwin.go](internal/desktop/multiwin.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go) +6|[client/photo_ocr_config.go](https://github.com/kami2k1/zalo-api/blob/main/client/photo_ocr_config.go), [client/desktop_protocol.go](https://github.com/kami2k1/zalo-api/blob/main/client/desktop_protocol.go)|[10](docs/JS-EVIDENCE.md#continuity-16)|—|
|`study/pc-26.12.20/main-dist/mainless-worker.js`|—|Đã đọc đoạn|[internal/desktop/message_cards.go](internal/desktop/message_cards.go)|—|[2](docs/JS-EVIDENCE.md#native-9)|—|
|`study/pc-26.12.20/main-dist/migration.js`|—|Đã đọc đoạn|[internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[2](docs/JS-EVIDENCE.md#native-11)|—|
|`study/pc-26.12.20/main-dist/preload-noti.js`|—|Đã đọc đoạn|[internal/desktop/desktop.go](internal/desktop/desktop.go), [internal/desktop/notif_popup_windows.go](internal/desktop/notif_popup_windows.go)|—|[1](docs/JS-EVIDENCE.md#native-13)|—|
|`study/pc-26.12.20/main-dist/preload-render.js`|—|Đã đọc đoạn|[internal/desktop/photo_session.go](internal/desktop/photo_session.go), [internal/desktop/photo_saved.go](internal/desktop/photo_saved.go), [internal/desktop/screenshot_hotkeys.go](internal/desktop/screenshot_hotkeys.go) +2|—|[3](docs/JS-EVIDENCE.md#native-14)|—|
|`study/pc-26.12.20/main-dist/preload-shared-worker.js`|—|Đã đọc đoạn|[internal/search/terms.go](internal/search/terms.go), [internal/desktop/inchat_query.go](internal/desktop/inchat_query.go), [internal/desktop/archive.go](internal/desktop/archive.go) +1|—|[4](docs/JS-EVIDENCE.md#history-search-notifications-12)|—|
|`study/pc-26.12.20/main-dist/preload-sqlite.js`|—|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go), [internal/desktop/local_data.go](internal/desktop/local_data.go)|—|[2](docs/JS-EVIDENCE.md#native-18)|—|
|`study/pc-26.12.20/main-dist/second-instance.js`|—|Đã đọc hết JS|[internal/desktop/run.go](internal/desktop/run.go)|—|[1](docs/JS-EVIDENCE.md#runtime-4)|—|
|`study/pc-26.12.20/main-dist/sentry.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#native-20)|—|
|`study/pc-26.12.20/main-dist/utility-process-media.js`|—|Đã đọc đoạn|[internal/desktop/photo_source.go](internal/desktop/photo_source.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go), [internal/desktop/paint.go](internal/desktop/paint.go)|—|[2](docs/JS-EVIDENCE.md#native-21)|—|
|`study/pc-26.12.20/main-dist/utility-process-sqlite.js`|—|Đã đọc đoạn|[internal/desktop/transfer_v1_rows.go](internal/desktop/transfer_v1_rows.go)|—|[2](docs/JS-EVIDENCE.md#native-23)|—|
|`study/pc-26.12.20/native/nativelibs/db-cross-v4/dist/binding.js`|—|Đã đọc hết JS|[internal/desktop/transfer_v1_host_windows.go](internal/desktop/transfer_v1_host_windows.go), [internal/desktop/transfer_v1_reader.go](internal/desktop/transfer_v1_reader.go)|—|[1](docs/JS-EVIDENCE.md#contracts-2)|—|
|`study/pc-26.12.20/native/nativelibs/file-utilities/index.js`|—|Đã đọc hết JS|[internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/single_instance_windows.go](internal/desktop/single_instance_windows.go), [internal/desktop/local_data.go](internal/desktop/local_data.go)|—|[2](docs/JS-EVIDENCE.md#cycle31b-26)|—|
|`study/pc-26.12.20/native/nativelibs/file-utils/index.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-16)|—|
|`study/pc-26.12.20/native/nativelibs/index.js`|—|Đã đọc hết JS|[internal/desktop/transfer_v1_host_windows.go](internal/desktop/transfer_v1_host_windows.go), [internal/desktop/transfer_v1_worker.js](internal/desktop/transfer_v1_worker.js)|—|[1](docs/JS-EVIDENCE.md#runtime-14)|—|
|`study/pc-26.12.20/native/nativelibs/mp4thumb/index.js`|—|Đã đọc hết JS|[internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/native_video.go](internal/desktop/native_video.go)|—|[2](docs/JS-EVIDENCE.md#controls-24)|—|
|`study/pc-26.12.20/native/nativelibs/os-sys-info/index.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-18)|—|
|`study/pc-26.12.20/native/nativelibs/sqlite3/index.js`|—|Đã đọc hết JS|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-19)|—|
|`study/pc-26.12.20/native/nativelibs/sqlite3/sqlite3-binding.js`|—|Đã đọc hết JS|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-20)|—|
|`study/pc-26.12.20/native/nativelibs/sqlite3/sqlite3.js`|—|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-21)|—|
|`study/pc-26.12.20/native/nativelibs/sqlite3/trace.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-22)|—|
|`study/pc-26.12.20/native/nativelibs/win-utils/index.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#runtime-23)|—|
|`study/pc-26.12.20/native/nativelibs/zalo-helper/index.js`|—|Đã đọc hết JS|[internal/desktop/transfer_v1_host_windows.go](internal/desktop/transfer_v1_host_windows.go)|—|[1](docs/JS-EVIDENCE.md#runtime-24)|—|
|`study/pc-26.12.20/native/nativelibs/zfile/index.js`|—|Đã đọc hết JS|[internal/storage/volume_windows.go](internal/storage/volume_windows.go), [internal/storage/volume_linux.go](internal/storage/volume_linux.go), [internal/desktop/profile_data.go](internal/desktop/profile_data.go)|—|[1](docs/JS-EVIDENCE.md#runtime-25)|—|
|`study/pc-26.12.20/native/nativelibs/zimage/index.js`|—|Đã đọc hết JS|[internal/desktop/profiles.go](internal/desktop/profiles.go), [internal/desktop/photo_large.go](internal/desktop/photo_large.go), [internal/desktop/photo_preview_cache.go](internal/desktop/photo_preview_cache.go)|—|[2](docs/JS-EVIDENCE.md#controls-21)|—|
|`study/pc-26.12.20/native/nativelibs/zjxl/index.js`|—|Đã đọc hết JS|[internal/desktop/photo_source.go](internal/desktop/photo_source.go), [internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[3](docs/JS-EVIDENCE.md#controls-22)|—|
|`study/pc-26.12.20/native/nativelibs/zlang/index.js`|—|Đã đọc đoạn|[internal/desktop/media_tools.go](internal/desktop/media_tools.go)|—|[1](docs/JS-EVIDENCE.md#runtime-28)|—|
|`study/pc-26.12.20/native/nativelibs/zocr/zocr.min.js`|—|Đã đọc hết JS|[internal/desktop/photo_ocr_selection.go](internal/desktop/photo_ocr_selection.go), [internal/desktop/photo_ocr.go](internal/desktop/photo_ocr.go), [internal/desktop/photo_ocr_backend.go](internal/desktop/photo_ocr_backend.go) +3|—|[6](docs/JS-EVIDENCE.md#native-25)|—|
|`study/pc-26.12.20/native/nativelibs/zwalker/index.js`|—|Đã đọc hết JS|[internal/desktop/local_data.go](internal/desktop/local_data.go)|—|[1](docs/JS-EVIDENCE.md#runtime-29)|—|
|`study/pc-26.12.20/pc-dist/compact-app-pc.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/desktop/right_panel.go](internal/desktop/right_panel.go), [internal/desktop/library.go](internal/desktop/library.go), [internal/desktop/library_paging.go](internal/desktop/library_paging.go) +8<br>Bản tách [internal/desktop/seen_retry.go](internal/desktop/seen_retry.go), [internal/desktop/outbound_activity.go](internal/desktop/outbound_activity.go), [internal/inbox/unread_receipts.go](internal/inbox/unread_receipts.go) +144|[client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go)<br>Bản tách [client/receipt_retry.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt_retry.go), [client/receipt.go](https://github.com/kami2k1/zalo-api/blob/main/client/receipt.go), [client/service_mobile_ids.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_mobile_ids.go) +29|[15](docs/JS-EVIDENCE.md#pc33-library-8)|426|
|`study/pc-26.12.20/pc-dist/cpu-heavy-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-27)|—|
|`study/pc-26.12.20/pc-dist/dal-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-28)|—|
|`study/pc-26.12.20/pc-dist/lazy/13.2dc47a38c7c156c1b28c.js`|—|Đã đọc hết JS|[internal/desktop/transfer_identity.go](internal/desktop/transfer_identity.go)|[client/service_profile.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_profile.go), [client/service_group.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go)|[1](docs/JS-EVIDENCE.md#chunks-4)|—|
|`study/pc-26.12.20/pc-dist/lazy/18.2c0ab3b819ab43c80fef.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-5)|—|
|`study/pc-26.12.20/pc-dist/lazy/19.ce0771912f8d280a7011.js`|—|Đã đọc hết JS|[internal/inbox/card.go](internal/inbox/card.go), [internal/desktop/message_cards_rich.go](internal/desktop/message_cards_rich.go)|—|[3](docs/JS-EVIDENCE.md#chunks-6)|—|
|`study/pc-26.12.20/pc-dist/lazy/20.2e49365378a9525619d5.js`|—|Đã đọc hết JS|[internal/desktop/message_cards_rich.go](internal/desktop/message_cards_rich.go)|—|[1](docs/JS-EVIDENCE.md#chunks-8)|—|
|`study/pc-26.12.20/pc-dist/lazy/21.f7e2ceb782db10d9a1da.js`|—|Đã đọc hết JS|[internal/inbox/card.go](internal/inbox/card.go)|[model/message.go](https://github.com/kami2k1/zalo-api/blob/main/model/message.go)|[1](docs/JS-EVIDENCE.md#chunks-9)|—|
|`study/pc-26.12.20/pc-dist/lazy/22.416c3c35c963cdc6b733.js`|—|Đã đọc hết JS|—|[model/id.go](https://github.com/kami2k1/zalo-api/blob/main/model/id.go)|[1](docs/JS-EVIDENCE.md#chunks-10)|—|
|`study/pc-26.12.20/pc-dist/lazy/48.c68581560773f1f8eb9f.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#chunks-11)|—|
|`study/pc-26.12.20/pc-dist/lazy/49.cf60f5040cbbc209daa9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-12)|—|
|`study/pc-26.12.20/pc-dist/lazy/5.6db33b19671bf84a44a5.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#chunks-2)|—|
|`study/pc-26.12.20/pc-dist/lazy/50.4c1c26c299c043e04ae1.js`|—|Đã đọc hết JS|[internal/desktop/login.go](internal/desktop/login.go)|—|[1](docs/JS-EVIDENCE.md#chunks-13)|—|
|`study/pc-26.12.20/pc-dist/lazy/51.74d25008bd10c90a18f1.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#chunks-14)|—|
|`study/pc-26.12.20/pc-dist/lazy/52.425c72181c2e75bfd5ee.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-15)|—|
|`study/pc-26.12.20/pc-dist/lazy/53.d4defcc3c81cd7dddec8.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-16)|—|
|`study/pc-26.12.20/pc-dist/lazy/54.a99a0a4d732ca0f79b59.js`|—|Đã đọc hết JS|[internal/desktop/message_cards_rich.go](internal/desktop/message_cards_rich.go)|—|[2](docs/JS-EVIDENCE.md#chunks-17)|—|
|`study/pc-26.12.20/pc-dist/lazy/55.a4a1df22018a8a9e648c.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-18)|—|
|`study/pc-26.12.20/pc-dist/lazy/56.23ed8cb9ace774c4b679.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-19)|—|
|`study/pc-26.12.20/pc-dist/lazy/57.1fb06ab006d6996f1268.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-20)|—|
|`study/pc-26.12.20/pc-dist/lazy/58.1736df8991e2a4b1ec56.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-21)|—|
|`study/pc-26.12.20/pc-dist/lazy/59.bd41d235947be6cdca8d.js`|—|Đã đọc hết JS|[internal/desktop/profiles.go](internal/desktop/profiles.go)|—|[1](docs/JS-EVIDENCE.md#chunks-22)|—|
|`study/pc-26.12.20/pc-dist/lazy/6.b522ac273edc506147a9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-3)|—|
|`study/pc-26.12.20/pc-dist/lazy/60.d2a25108267cebffc9de.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-23)|—|
|`study/pc-26.12.20/pc-dist/lazy/61.314f5ea12a9aafe6a975.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#chunks-24)|—|
|`study/pc-26.12.20/pc-dist/lazy/62.8a5750b0b6fd8e8c7671.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#chunks-25)|—|
|`study/pc-26.12.20/pc-dist/lazy/63.0ca9eb734055b10813bb.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-26)|—|
|`study/pc-26.12.20/pc-dist/lazy/64.d83b832158dbd713a1be.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-27)|—|
|`study/pc-26.12.20/pc-dist/lazy/65.4193ce6d4f687432d9b5.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-28)|—|
|`study/pc-26.12.20/pc-dist/lazy/66.d19b4c49355c8c622fc0.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-29)|—|
|`study/pc-26.12.20/pc-dist/lazy/67.303743f81926233d46af.js`|—|Đã đọc hết JS|[internal/desktop/settings_modal.go](internal/desktop/settings_modal.go)|—|[1](docs/JS-EVIDENCE.md#chunks-30)|—|
|`study/pc-26.12.20/pc-dist/lazy/68.3dcdc2e469c42519ca9f.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-31)|—|
|`study/pc-26.12.20/pc-dist/lazy/69.d129e07f5a2d144506cb.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-32)|—|
|`study/pc-26.12.20/pc-dist/lazy/70.71c05fe991828ca17469.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-33)|—|
|`study/pc-26.12.20/pc-dist/lazy/71.3f430061693ad14d19dd.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-34)|—|
|`study/pc-26.12.20/pc-dist/lazy/72.84cd198315feefa608d9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-35)|—|
|`study/pc-26.12.20/pc-dist/lazy/73.57a2a597d70931d81de9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#chunks-36)|—|
|`study/pc-26.12.20/pc-dist/lazy/74.459066c64e07f9703bb4.js`|—|Đã đọc đoạn|[internal/desktop/richtext.go](internal/desktop/richtext.go)|—|[1](docs/JS-EVIDENCE.md#chunks-37)|—|
|`study/pc-26.12.20/pc-dist/lazy/ai-translation-language-model.26cb6b2251f21595afbe.js`|—|Đã đọc đoạn|[internal/desktop/media_tools.go](internal/desktop/media_tools.go)|—|[1](docs/JS-EVIDENCE.md#renderer-2)|—|
|`study/pc-26.12.20/pc-dist/lazy/countries.21aa61f7ae80a9c8f3cc.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-3)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker-znotification.b1cc92ea190930e1f9a5.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-4)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker.80680317b79fefd9f122.js`|—|Đã đọc đoạn|[internal/desktop/transfer_recovery.go](internal/desktop/transfer_recovery.go), [internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go), [internal/desktop/transfer_reprepare.go](internal/desktop/transfer_reprepare.go) +16|[client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_group.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go)|[17](docs/JS-EVIDENCE.md#continuity-24)|426|
|`study/pc-26.12.20/pc-dist/lazy/default-login-render-shared-worker-znotification.610ae4a8fd188a79f0ec.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-6)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-render-shared-worker.adf2df48f327b7ec6a06.js`|—|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#renderer-7)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-render.c5276233a109f1b3173a.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#renderer-8)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup-shared-worker-znotification.ddc69d659fe7615915db.js`|—|Đã đọc hết JS|[internal/desktop/tray_windows.go](internal/desktop/tray_windows.go), [internal/desktop/notif_popup_windows.go](internal/desktop/notif_popup_windows.go), [internal/desktop/desktop.go](internal/desktop/desktop.go) +1|—|[6](docs/JS-EVIDENCE.md#pc33-tray-2)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup-shared-worker.c73657f2801b1e81ccbd.js`|—|Đã đọc đoạn|[internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#renderer-10)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup.0252309368268807332f.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-11)|—|
|`study/pc-26.12.20/pc-dist/lazy/default-main-startup-shared-worker.b92a6126ce45751e144a.js`|—|Đã đọc đoạn|[internal/desktop/library_paging.go](internal/desktop/library_paging.go), [internal/desktop/library.go](internal/desktop/library.go), [internal/desktop/right_panel.go](internal/desktop/right_panel.go) +7|—|[14](docs/JS-EVIDENCE.md#pc33-library-2)|—|
|`study/pc-26.12.20/pc-dist/lazy/lang-en.8cf352d5273d25edd86d.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-13)|—|
|`study/pc-26.12.20/pc-dist/lazy/lang-vi.ec5bc9d0e1fba3fd39ad.js`|—|Đã đọc đoạn|[internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go)|—|[1](docs/JS-EVIDENCE.md#renderer-14)|—|
|`study/pc-26.12.20/pc-dist/lazy/login-startup.eb134248b65e8df8e93f.js`|—|Đã đọc đoạn|[internal/desktop/login.go](internal/desktop/login.go)|—|[1](docs/JS-EVIDENCE.md#renderer-15)|—|
|`study/pc-26.12.20/pc-dist/lazy/main-startup.46483c35d71ca7a89063.js`|—|Đã đọc đoạn|[internal/desktop/outbound_activity.go](internal/desktop/outbound_activity.go), [internal/desktop/seen_retry.go](internal/desktop/seen_retry.go), [internal/desktop/transfer_recovery.go](internal/desktop/transfer_recovery.go) +38|[client/client_events.go](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go), [client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/group_community_member_quota.go](https://github.com/kami2k1/zalo-api/blob/main/client/group_community_member_quota.go) +4|[50](docs/JS-EVIDENCE.md#continuity-8)|9|
|`study/pc-26.12.20/pc-dist/lazy/vendors-login-main-startup-shared-worker-znotification.9aeecb49ee7424a9edee.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#renderer-17)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-login-main-startup-shared-worker.341c4dee496e7f024e1b.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-18)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-login-render-shared-worker-znotification.88117ba2517e66e2d722.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-19)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-login-render-shared-worker.49f86da6f95e19dfd10d.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-20)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-login-startup-main-startup-shared-worker.33ae9210e8938a832771.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-21)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-main-startup-shared-worker.23b666b3d1344d0500c9.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#renderer-22)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-main-startup.c2a7cc2a9853fab36fb2.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-23)|—|
|`study/pc-26.12.20/pc-dist/lazy/vendors-shared-worker.f311df8028ec5e36b24b.js`|—|Đã đọc đoạn|[internal/syncwire/v2.go](internal/syncwire/v2.go)|—|[1](docs/JS-EVIDENCE.md#renderer-24)|—|
|`study/pc-26.12.20/pc-dist/lazy/zinp-playground.2ee3d128af6ce48f4218.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-25)|—|
|`study/pc-26.12.20/pc-dist/libs/libsignal-protocol.static.js`|—|Chưa rà|—|—|—|—|
|`study/pc-26.12.20/pc-dist/login.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-29)|—|
|`study/pc-26.12.20/pc-dist/mainless-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-30)|—|
|`study/pc-26.12.20/pc-dist/opfs-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-31)|—|
|`study/pc-26.12.20/pc-dist/pdf-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-32)|—|
|`study/pc-26.12.20/pc-dist/preview-thumb-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/photo/embedded.go](internal/photo/embedded.go), [internal/desktop/photo_placeholder.go](internal/desktop/photo_placeholder.go)|—|[1](docs/JS-EVIDENCE.md#renderer-33)|—|
|`study/pc-26.12.20/pc-dist/render.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|—|—|[1](docs/JS-EVIDENCE.md#renderer-34)|—|
|`study/pc-26.12.20/pc-dist/search-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/desktop/all_search.go](internal/desktop/all_search.go)|—|[1](docs/JS-EVIDENCE.md#renderer-35)|—|
|`study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/desktop/transfer_repair.go](internal/desktop/transfer_repair.go), [internal/desktop/transfer_v2_groups.go](internal/desktop/transfer_v2_groups.go), [internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go) +31|[client/client_events.go](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go), [event/system.go](https://github.com/kami2k1/zalo-api/blob/main/event/system.go), [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go) +3|[52](docs/JS-EVIDENCE.md#continuity-20)|—|
|`study/pc-26.12.20/pc-dist/sqlite.8d29812a9ec1789a3a18.js`|—|Đã đọc hết JS|—|—|[1](docs/JS-EVIDENCE.md#renderer-37)|—|
|`study/pc-26.12.20/pc-dist/sync-v2-sub-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/desktop/phone_transfer.go](internal/desktop/phone_transfer.go), [internal/desktop/transfer_import_rows.go](internal/desktop/transfer_import_rows.go), [internal/syncwire/v2.go](internal/syncwire/v2.go) +1|—|[2](docs/JS-EVIDENCE.md#renderer-38)|—|
|`study/pc-26.12.20/pc-dist/trust-worker.8d29812a9ec1789a3a18.js`|—|Chưa rà|—|—|—|—|
|`study/pc-26.12.20/pc-dist/zd-worker.8d29812a9ec1789a3a18.js`|—|Đã đọc đoạn|[internal/desktop/photo_source.go](internal/desktop/photo_source.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go)|—|[1](docs/JS-EVIDENCE.md#renderer-40)|—|
|`study/pc-26.12.20/pc-dist/znotification.8d29812a9ec1789a3a18.js`|—|Đã đọc hết JS|[internal/desktop/notif_render.go](internal/desktop/notif_render.go), [internal/desktop/notif_popup_windows.go](internal/desktop/notif_popup_windows.go), [internal/desktop/desktop.go](internal/desktop/desktop.go) +1|[client/notification_timing.go](https://github.com/kami2k1/zalo-api/blob/main/client/notification_timing.go)|[7](docs/JS-EVIDENCE.md#history-search-notifications-31)|—|

### Zalo PC 26.10.20

| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |
|---|---|---|---|---|---:|---:|
|`upstream/bootstrap.js`|—|Chưa rà|—|—|—|—|
|`upstream/libs/perf-tracing/runtime.js`|—|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#runtime-5)|—|
|`upstream/main-dist/0.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/10.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/9.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/compact-app-preload.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/compact-app.js`|—|Chưa rà|Bản tách [internal/desktop/forward_dialog_ui.go](internal/desktop/forward_dialog_ui.go), [internal/desktop/popout_chat.go](internal/desktop/popout_chat.go), [internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go) +21|Bản tách [client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|—|—|
|`upstream/main-dist/main.js`|—|Chưa rà|Bản tách [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/desktop_picker.go](internal/desktop/desktop_picker.go), [internal/desktop/popout_chat.go](internal/desktop/popout_chat.go) +32|Bản tách [client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)|—|—|
|`upstream/main-dist/mainless-worker.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/migration.js`|—|Chưa rà|Bản tách [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/run.go](internal/desktop/run.go)|—|—|—|
|`upstream/main-dist/preload-noti.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/preload-render.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/preload-shared-worker.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/preload-sqlite.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/second-instance.js`|—|Trùng đoạn|Trùng [internal/desktop/run.go](internal/desktop/run.go)|—|[1](docs/JS-EVIDENCE.md#runtime-4)|—|
|`upstream/main-dist/sentry.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/utility-process-media.js`|—|Chưa rà|—|—|—|—|
|`upstream/main-dist/utility-process-sqlite.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/db-cross-v4/dist/binding.js`|—|Trùng đoạn|Trùng [internal/desktop/transfer_v1_host_windows.go](internal/desktop/transfer_v1_host_windows.go), [internal/desktop/transfer_v1_reader.go](internal/desktop/transfer_v1_reader.go)|—|[1](docs/JS-EVIDENCE.md#contracts-2)|—|
|`upstream/native/nativelibs/file-utilities/index.js`|—|Trùng đoạn|Trùng [internal/desktop/profile_data.go](internal/desktop/profile_data.go), [internal/desktop/single_instance_windows.go](internal/desktop/single_instance_windows.go), [internal/desktop/local_data.go](internal/desktop/local_data.go)|—|[2](docs/JS-EVIDENCE.md#cycle31b-26)|—|
|`upstream/native/nativelibs/file-utils/index.js`|—|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#runtime-16)|—|
|`upstream/native/nativelibs/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/logger/abstract.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/logger/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/logger/logger.config.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/mp4thumb/index.js`|—|Trùng đoạn|Trùng [internal/desktop/attachment.go](internal/desktop/attachment.go), [internal/desktop/native_video.go](internal/desktop/native_video.go)|—|[2](docs/JS-EVIDENCE.md#controls-24)|—|
|`upstream/native/nativelibs/os-sys-info/index.js`|—|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#runtime-18)|—|
|`upstream/native/nativelibs/sqlite3/index.js`|—|Trùng đoạn|Trùng [internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-19)|—|
|`upstream/native/nativelibs/sqlite3/sqlite3-binding.js`|—|Trùng đoạn|Trùng [internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-20)|—|
|`upstream/native/nativelibs/sqlite3/sqlite3.js`|—|Trùng đoạn|Trùng [internal/desktop/archive.go](internal/desktop/archive.go)|—|[1](docs/JS-EVIDENCE.md#runtime-21)|—|
|`upstream/native/nativelibs/sqlite3/trace.js`|—|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#runtime-22)|—|
|`upstream/native/nativelibs/v8-profiles/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/win-utils/index.js`|—|Trùng đoạn|—|—|[1](docs/JS-EVIDENCE.md#runtime-23)|—|
|`upstream/native/nativelibs/zcall/binding.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zcall/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zcall/screen-object-canvas.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zcall/screen-object.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zcall/vcmac.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zfile/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zimage/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zjxl/index.js`|—|Chưa rà|—|—|—|—|
|`upstream/native/nativelibs/zlang/index.js`|—|Trùng đoạn|Trùng [internal/desktop/media_tools.go](internal/desktop/media_tools.go)|—|[1](docs/JS-EVIDENCE.md#runtime-28)|—|
|`upstream/native/nativelibs/zocr/zocr.min.js`|—|Trùng đoạn|Trùng [internal/desktop/photo_ocr_selection.go](internal/desktop/photo_ocr_selection.go), [internal/desktop/photo_ocr.go](internal/desktop/photo_ocr.go), [internal/desktop/photo_ocr_backend.go](internal/desktop/photo_ocr_backend.go) +3|—|[6](docs/JS-EVIDENCE.md#native-25)|—|
|`upstream/native/nativelibs/zwalker/index.js`|—|Trùng đoạn|Trùng [internal/desktop/local_data.go](internal/desktop/local_data.go)|—|[1](docs/JS-EVIDENCE.md#runtime-29)|—|
|`upstream/pc-dist/compact-app-pc.f32c58b63b6f4273a8a4.js`|—|Đã đọc đoạn|[internal/desktop/sticker_suggestion.go](internal/desktop/sticker_suggestion.go)<br>Bản tách [internal/desktop/unread.go](internal/desktop/unread.go), [internal/desktop/sync.go](internal/desktop/sync.go), [internal/desktop/message_info_status.go](internal/desktop/message_info_status.go) +4|[client/service_sticker.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_sticker.go)<br>Bản tách [client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go), [client/service_message.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_message.go), [client/service_group.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_group.go)|[1](docs/JS-EVIDENCE.md#media-119)|426|
|`upstream/pc-dist/cpu-heavy-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/dal-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/0.10688555776004759ed0.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/12.4dbae407df19f0eae8d2.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/17.8a9bbb19b4814c8ea0c9.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/18.85deef88fd7f0a2e323a.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/19.92f43961ee1401ebfbf7.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/20.342fbd5f1e5405d437b4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/45.d08ecfbc09f8cf9b2fa4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/46.eba9877a0fb13a96688d.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/47.0321d372b6315164f781.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/48.7ebb2b1ddad6bd1fa6e0.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/49.ec06051e356b1dfa5f01.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/50.48efb013d10db42669b9.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/51.be90e7fb0f631b82c074.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/52.1ea9c6f61bbee99cccf5.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/53.73c1bd17f0d6db100bf1.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/54.3d5435d2af891e727952.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/55.d1e825309378827ee264.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/56.87f3dc3db1dba3ca1da3.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/57.cdb0a31898d440eb037d.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/58.c220288d034596dce179.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/59.0cfadf86655eb1070403.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/6.b6639ec57f99a61d6a60.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/60.af36a55777b0bca2fe48.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/61.8e601b1c1269d40ee16b.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/62.8b50f6e7503256c98920.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/63.7f0a6ae57e25540d0908.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/64.5b054957a1310ace92d2.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/65.e442b3426a232ac78365.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/66.8bffa656b4c3e86f751c.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/67.e6ef601af7f0f72c7ee5.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/68.b1fb6334b3bd9830364f.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/69.97206a574892b2f38fba.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/70.b77aa209bbd433e55e52.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/ai-translation-language-model.63eefce646b1e7a8355b.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/countries.efd555a8eb5da0f644de.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-main-startup-shared-worker-znotification.aafd08147de6e983b76f.js`|—|Khớp API|API [internal/desktop/account_tools.go](internal/desktop/account_tools.go), [internal/desktop/directory.go](internal/desktop/directory.go), [internal/desktop/actions.go](internal/desktop/actions.go) +59|API [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_org.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_org.go), [client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go) +16|—|426|
|`upstream/pc-dist/lazy/default-login-main-startup-shared-worker.dc4740d6fdf4cf760c31.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-render-shared-worker-znotification.bc10d4fc9e423c407115.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-render-shared-worker.09de2d8e0cc06d14906d.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-render.dc51d7e4150dfd0aae85.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-startup-main-startup-shared-worker-znotification.aa2b4a7eeda68a9f5e59.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-startup-main-startup-shared-worker.c46b8a9c38819ca02af3.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-login-startup-main-startup.ec73261654e4ce9540ac.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/default-main-startup-shared-worker.1614f4b9d9466b9c0de1.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/lang-en.d1f111fc88da27995037.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/lang-vi.37d8a4a8c41f4c3c609b.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/login-startup.e0953d5b26849f074f43.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/main-startup.e7df64fe0566d4b30368.js`|—|Đã đọc đoạn|[internal/desktop/photo_preview_cache.go](internal/desktop/photo_preview_cache.go), [internal/desktop/photo_viewer.go](internal/desktop/photo_viewer.go), [internal/desktop/attachment.go](internal/desktop/attachment.go) +3|[client/service_file.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_file.go), [client/phone_sync_config.go](https://github.com/kami2k1/zalo-api/blob/main/client/phone_sync_config.go), [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go)|[5](docs/JS-EVIDENCE.md#media-113)|9|
|`upstream/pc-dist/lazy/vendors-login-main-startup-shared-worker-znotification.dd8f2d7fd560caec2a39.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-login-render-shared-worker-znotification.aae872b4641c395ab90c.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-login-render-shared-worker.eadda6f305bf492b3efc.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-login-startup-main-startup-shared-worker.d1c542f83f73b2ff2734.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-main-startup-shared-worker.cc71a3c9ee8b7d1d2b12.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-main-startup.5a35ffce877344227ae9.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/lazy/vendors-shared-worker.c9d7ff38e94a65f8e414.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/libs/libsignal-protocol.static.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/login.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/mainless-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/opfs-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/pdf-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/preview-thumb-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/render.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/search-worker.f32c58b63b6f4273a8a4.js`|—|Khớp API|API [internal/desktop/account_tools.go](internal/desktop/account_tools.go), [internal/desktop/directory.go](internal/desktop/directory.go), [internal/desktop/actions.go](internal/desktop/actions.go) +59|API [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_org.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_org.go), [client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go) +16|—|426|
|`upstream/pc-dist/shared-worker.f32c58b63b6f4273a8a4.js`|—|Đã đọc đoạn|[internal/desktop/transfer_completion.go](internal/desktop/transfer_completion.go), [internal/desktop/image_prefetch.go](internal/desktop/image_prefetch.go), [internal/desktop/transfer_v1_reader.go](internal/desktop/transfer_v1_reader.go) +3|[client/client_events.go](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go)|[3](docs/JS-EVIDENCE.md#media-115)|—|
|`upstream/pc-dist/sqlite.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/sync-v2-sub-worker.f32c58b63b6f4273a8a4.js`|—|Khớp API|API [internal/desktop/account_tools.go](internal/desktop/account_tools.go), [internal/desktop/directory.go](internal/desktop/directory.go), [internal/desktop/actions.go](internal/desktop/actions.go) +59|API [client/service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), [client/service_org.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_org.go), [client/service_conv.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_conv.go) +16|—|426|
|`upstream/pc-dist/trust-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/zd-worker.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
|`upstream/pc-dist/znotification.f32c58b63b6f4273a8a4.js`|—|Chưa rà|—|—|—|—|
