# Kiểm tra API theo màn hình

Ngày kiểm tra 2026-12-27 18:18 UTC. App ở commit `b60c890`, core public đã kiểm tra ở commit `1229536`.

## Phạm vi

Kiểm tra này lần theo lời gọi từ UI Go đến service của core, đối chiếu chuỗi route với bundle PC gốc, rồi chạy các test hợp đồng bằng mock và fixture. Không dùng tài khoản thật, cookie thật, cuộc gọi thật hoặc điện thoại thật trong lượt này.

## Kết quả tổng hợp

| Hạng mục | Kết quả |
| --- | --- |
| Route core so với PC gốc | 424/424 đường dẫn core xuất hiện trong 72 tệp JS, 427/433 cặp phương thức và mã lệnh khớp |
| Danh sách route chi tiết | [`API-CONTRACTS.tsv`](API-CONTRACTS.tsv), [`API-ROUTE-CROSSCHECK.tsv`](API-ROUTE-CROSSCHECK.tsv) và [`API-RENDERER-ONLY.tsv`](API-RENDERER-ONLY.tsv) |
| App gọi service | Các nhóm UI chính đã có lời gọi tương ứng trong `session.go`, `sync.go`, `group_admin.go`, `calls.go`, `catalog.go`, `shared_board.go`, `phone_transfer.go` và các file liên quan |
| Contract tests | Các test hợp đồng, UI và phục hồi hiện chạy qua |
| Core tests | `go test -count=1 ./...` pass |
| App internal tests | `go test -count=1 ./internal/...` pass |
| Static vet | `go vet ./...` pass với app và core |
| Full SDL suite | 797 test ứng dụng pass, 7 bài bỏ qua do cần thiết bị hoặc GPU thật |
| Live account/device | Chưa xác minh trong lượt này vì không mở tài khoản và không thao tác điện thoại thật |

## Ma trận màn hình

| Màn hình hoặc luồng | File chính | API hoặc event chính | Kết quả |
| --- | --- | --- | --- |
| Đăng nhập, phiên và tài khoản | `login.go`, `session.go`, `settings_modal.go`, `account_tools.go`, `desktop.go` | Auth login/session/QR, active devices, password/2FA, profile update, privacy, auto-delete, block sharing | Đã đối chiếu route và test session/auth |
| Danh sách chat, chat detail và hội thoại | `sync.go`, `timeline.go`, `groups.go`, `actions.go`, `archived_chats.go`, `hidden_chats.go` | Conv preload/pin/unread, Message/Group send/edit/delete/quote/react/typing, group status | Đã chạy test cloud cursor, outgoing routes, unread và receipt |
| F5, lịch sử và cloud | `offline_reload.go`, `cloud.go`, `cloud_checkpoint.go`, `background_sync.go` | `/api/cm/*`, `get-last-msgs`, offline checkpoint, range/old/recent paging | Đã chạy test cursor, paging, retry và restart |
| Tìm kiếm, link và chooser | `all_search.go`, `links.go`, `chooser.go` | RangeGetV2, ParseLink/RenewLink/ScanURL, group invite preview/join, board pin chooser | Đã đối chiếu route và test search/link/chooser |
| Soạn tin, forward, sticker và GIF | `attachment.go`, `forward_wire.go`, `gif_picker.go`, `stickers.go`, `message_cards_rich.go` | Message/Group send routes, file upload, forward, sticker/GIF, contact card | Đã chạy outgoing, file, sticker và forward contract tests |
| Media library và viewer | `library.go`, `photo_viewer.go`, `paint.go`, `paste.go` | Media store list/preview/remove, authenticated media fetch, local capture/paste | Đã chạy media store, attachment checksum và crop/viewer tests |
| Danh bạ, bạn bè và hồ sơ | `contact_center.go`, `directory.go`, `profiles.go`, `member_profiles.go`, `sender_profiles.go`, `social.go`, `social_service.go`, `mute.go`, `right_panel.go` | Friend request/block/recommend, profile/avatar, group member hydration, mute, OA | Đã chạy directory, social, profile and member contract tests |
| Nhóm và cộng đồng | `group_admin.go`, `community.go` | Group create/info/member moderation/invite/link/quota/upgrade, blocked and pending members | Đã chạy group admin, community quota and invite tests |
| Cuộc gọi, camera và chia sẻ màn hình | `calls.go`, `call_ui.go`, `call_media_state.go`, `camera.go`, `screen_share_*`, `share_audio_*` | Voicecall 1-1/group, hold/upgrade, share screen, camera and system audio state | Đã chạy call lifecycle, upstream parity, camera and screen-share tests |
| Board, lịch, todo và poll | `shared_board.go`, `account_tasks.go`, `todo_workspace.go`, `polls.go` | Board pin/topic/reminder, todo CRUD/status/ding/verify, poll lifecycle | Đã chạy board/calendar and poll/todo tests |
| Catalog và tiện ích doanh nghiệp | `catalog.go`, `business_tools.go`, `auto_reply.go`, `broadcast.go`, `labels_sync.go` | Product catalog CRUD/photo/card, auto-reply, broadcast, labels | Đã chạy catalog, business and broadcast contract tests |
| Đồng bộ điện thoại V1/V2 | `phone_transfer.go`, `transfer_receive.go`, `transfer_ui.go`, `phone_sync_mode.go` | V1 `/api/message/*` plus syncmsg control, V2 request-sync, WS 590/591/592, ACK/dispose | Đã chạy V1/V2 happy path, late chunk, wake 592, checksum, cancel, recovery |
| Router E2EE và wire decoder | `e2ee_router.go`, `sync_v2_proto.go` | E2EE route family, legacy fallback, sync chunk/protobuf decode | Đã chạy E2EE catalog and zproto tests |

## Các API được gọi gián tiếp

Một số method không xuất hiện dưới dạng `c.Service.Method` ở màn hình vì đi qua router hoặc kiểu dữ liệu.

- E2EE đi qua `e2ee_router.go` và bộ route `/api/e2ee/pc/...` với fallback tương thích. Test `TestE2EECoreAPICatalogCompleteAndLegacyVerification` pass.
- V1 và V2 phone sync đi qua `phone_transfer.go`, `transfer_receive.go` và WebSocket control events. Test correlation, late push, wake 592 và recovery pass.
- Call native signal đi qua `calls.go` và event dispatcher, sau đó mới gọi route voicecall. Test state machine và upstream parity pass.
- Protobuf sync message có method như `Message.SyncChunk` để giải mã dữ liệu, không phải endpoint HTTP bị bỏ sót.

## Điểm cần theo dõi

- Bốn lời gọi đang cố ý best-effort và bỏ lỗi ở `contact_center.go:805-806`, `desktop.go:1297`, `group_admin.go:2152-2153`. Chúng là đánh dấu tab đã đọc, trạng thái foreground và preflight quota. Nếu muốn hiển thị lỗi mạng cho người dùng, cần thêm trạng thái UI riêng. Chưa đổi vì thay đổi đó có thể làm popup nền hiện lỗi không cần thiết.
- Core có các method dự phòng hoặc dành cho enterprise, LAN, E2EE và legacy chưa có nút riêng trên UI hiện tại. Chúng không phải route sai. Những method này chỉ nên mở UI sau khi có yêu cầu tính năng và test payload tương ứng.
- Live status của server, quyền tài khoản, phiên điện thoại và response code thật chưa thể kết luận từ fixture. Cần một lần kiểm thử có tài khoản riêng để xác minh response payload thực tế.

## Bằng chứng test chính

- `TestExtendedRoutes`
- `TestOutgoingSDKRoutes` và `TestOutgoingT03CoreRoutesAndReceipts`
- `TestE2EECoreAPICatalogCompleteAndLegacyVerification`
- `TestSyncP2AutomaticCloudV2OpenScrollAndRange` và `TestSyncP2GetLastMsgsUsesStoredCursorsAndReconcilesUndo`
- `TestPhoneTransferV2HappyPath`, `TestPhoneTransferV1PullMobileAndCrossDBHappyPath`, `TestPhoneTransferV1UsesLatePushedChunkAfterCrossDBTransientError`
- `TestPhoneTransferChecksumAndAccountMismatchRejection`, `TestPhoneTransferImportRollbackAndErrorRecovery`, `TestPhoneTransferOnSyncStateCorrelation`
- `TestCallUpstreamParityStaleRetryAndWireRules`
- `TestLibraryServerMediaStoreAPIs`, `TestCatalogPaginationAndCRUD`, `TestCatalogProductCRUDPhotoUploadAndReorder`
- `TestStickerCoreSendAndServiceRoutes`, `TestUnreadGetLastSeenHydration`, `TestReadOnlyAfterFocusedPresentation`

## Kết luận

Không thấy route API nào lệch so với PC gốc trong phạm vi bundle đã phân tích. Các lỗi người dùng mô tả trước đó tập trung ở lifecycle đồng bộ, timeout, checkpoint, trạng thái unread và UI refresh. Những phần đó đã có test riêng. Phần còn thiếu để gọi là xác minh hoàn toàn là chạy từng màn hình với tài khoản test và điện thoại test, vì mock không thể chứng minh server có trả dữ liệu cho phiên thật.

## Phụ lục lời gọi trực tiếp theo file

Danh sách dưới đây được sinh từ mã Go hiện tại. Các dòng này là lời gọi service được tìm thấy, không phải danh sách endpoint suy đoán.

- `account_tasks.go` — Board.AckDingTodo x1; Board.CreateTodo x1; Board.DeleteTodo x1; Board.DingTodo x1; Board.GetTodo x1; Board.ListTodos x1; Board.UpdateTodo x1; Board.UpdateTodoStatus x1; Board.VerifyTodo x1; Group.GetInfo x1
- `account_tools.go` — Conv.GetAutoDelete x1; Conv.GetBlockSharing x2; Conv.UpdateAutoDelete x1; Conv.UpdateBlockSharing x1; Group.UpdateAvatar x1; Profile.UploadAvatar x1; Raw.Error x1
- `actions.go` — Conv.UpdateAutoDelete x1; Conv.UpdateBlockSharing x1; Friend.Remove x1; Group.DeleteConversation x1; Group.DeleteMsg x1; Message.DeleteConversation x1; Profile.BlockOA x1; Profile.UnblockOA x1
- `all_search.go` — Cloud.RangeGetV2 x1
- `archived_chats.go` — Conv.ListArchived x1; Conv.UpdateArchived x1
- `attachment.go` — File.GetMediaUploadURL x1; File.SendAsyncFile x1; File.SendFile x1; File.SendPhoto x1; File.SendPhotoDirect x2; File.SendPhotoOriginal x2; File.SendPhotoURL x1; File.SendVideo x1; File.ShareFile x1; File.UploadAsyncChunk x1; File.UploadPhotoOriginal x1; file.Close x1; file.Stat x1
- `background_sync.go` — raw.StripGroupPrefix x2
- `calls.go` — Call.AcceptMediaCall x1; Call.CancelCall x1; Call.DialMediaCall x1; Call.EndCall x1; Call.GetInfo x1; Call.GroupCallBroadcast x1; Call.GroupCallCancel x1; Call.GroupCallEnd x1; Call.GroupCallFinish x1; Call.GroupCallInfo x1; Call.GroupCallInvite x1; Call.GroupCallJoin x1; Call.GroupCallNotify x1; Call.GroupCallPing x1; Call.GroupCallReply x1; Call.GroupCallRingRing x1; Call.GroupCallShareScreen x1; Call.HoldReq x1; Call.HoldResp x1; Call.LogEndCall x1; Call.NotifyIncomingRinging x1; Call.RequestAudioToVideo x1; Call.RequestShareScreen x1; Call.UnholdReq x1; Call.UnholdResp x1; Group.GetInfo x1
- `catalog.go` — Catalog.CreateCatalog x2; Catalog.CreateProduct x1; Catalog.DeleteCatalog x2; Catalog.DeleteProduct x2; Catalog.ListCatalogs x2; Catalog.ListProducts x3; Catalog.MultiDeleteProducts x2; Catalog.RegisterCatalog x2; Catalog.UpdateCatalog x2; Catalog.UpdateProduct x1; Catalog.UploadProductPhoto x1; Catalog.ViewProduct x2; Group.SendLink x1; Message.SendLink x1
- `chooser.go` — Board.MultiUnpin x1; Board.MultiUnpinFriendBoard x1; Board.ReorderFriendBoard x1; Board.UpdatePinOrder x1; Cloud.RangeGetV2 x1; Group.GetHistory x1
- `cloud.go` — Cloud.FetchOldV2 x1; Cloud.FetchRangeV2 x1; Cloud.FetchRecentV2 x1
- `cloud_checkpoint.go` — Conv.GetGroupOfflineCM x1
- `community.go` — Conv.GetBlockSharing x1; Friend.Accept x1; Friend.ListBlockedV2 x1; Friend.ListRecommendsV2 x1; Friend.ListSentRequests x1; Friend.Reject x1; Friend.RemoveRecommendV2 x1; Friend.Unblock x1; Friend.UndoRequest x1; Group.AddBlockedMembers x1; Group.DeleteInviteBox x1; Group.GetInfo x3; Group.GetInviteBoxInfo x1; Group.GetLinkDetail x2; Group.JoinInviteBox x1; Group.Kick x1; Group.ListBlockedMembers x1; Group.ListInviteBox x1; Group.ListPendingMembers x1; Group.RemoveBlockedMembers x1; Group.ReviewPendingMembers x1
- `contact_center.go` — Friend.Accept x1; Friend.Block x1; Friend.BlockFeed x1; Friend.GetLastReadContactTab x1; Friend.GetProfile x1; Friend.GetRelatedGroups x1; Friend.GetRequestStatus x1; Friend.ListBlockedV2 x1; Friend.ListRecommendsV2 x1; Friend.ListSentRequests x1; Friend.MultiGetContexts x1; Friend.MultiGetProfiles x1; Friend.MultiGetQR x1; Friend.ReadContactTab x1; Friend.ReadRequests x1; Friend.Reject x1; Friend.Remove x1; Friend.RemoveRecommend x1; Friend.RemoveRecommendV2 x1; Friend.SearchByUsername x1; Friend.SendRequest x1; Friend.Unblock x1; Friend.UndoRequest x1; Friend.UpdateCloseFriend x1; Group.DeleteInviteBox x1; Group.GetMultiInfo x1; Group.GetMultiInfoV2 x1; Group.JoinInviteBox x1; Group.ListInviteBox x1; Profile.BlockOA x1; Profile.DeleteAvatars x1; Profile.GetActivePCWeb x1; Profile.GetCloseFriends x1; Profile.GetLastOnline x1; Profile.GetOnlineFriends x1; Profile.ListAvatars x1; Profile.ReportAbuse x1; Profile.ReportAbuseV2 x1; Profile.ReuseAvatar x1; Profile.SetMode x1; Profile.UnblockOA x1; Profile.Update x1; Profile.VerifyFriend x1
- `desktop.go` — Profile.ChangeFgToBg x1; Profile.UpdateLanguage x1
- `directory.go` — Group.GetMultiInfo x1; Group.GetMultiInfoV2 x1; Group.ListV3 x1; Group.ListV4 x1; Profile.GetMiniProfiles x1
- `e2ee_router.go` — Group.ListE2EE x1
- `forward_wire.go` — Group.Forward x1; Group.MultiForward x1; Group.SendContact x1; Message.Forward x1; Message.MultiForward x1; Message.SendContact x1
- `gif_picker.go` — Group.SendGIF x1; Message.SendGIF x1
- `group_admin.go` — Conv.UpdateBlockSharing x1; Group.AddAdmins x2; Group.AddBlockedMembers x1; Group.Analyse x1; Group.ChangeOwner x1; Group.Create x1; Group.DisableLink x1; Group.Disperse x1; Group.GetCommunityMemberQuota x3; Group.GetCommunityQuota x1; Group.GetInfo x7; Group.GetInfoByLinkAll x1; Group.GetUserContexts x1; Group.Invite x1; Group.JoinByLink x1; Group.Kick x1; Group.Leave x1; Group.ListPendingMembers x1; Group.MultiInvite x1; Group.MultiKick x1; Group.RemoveAdmins x2; Group.RemoveBlockedMembers x1; Group.ResetLink x2; Group.ReviewPendingMembers x2; Group.UpdateSetting x1; Group.UpgradeCommunity x1; Profile.GetGroupMembers x1; Profile.GetMiniProfiles x1
- `hidden_chats.go` — Conv.AddRemoveHidden x1; Conv.ListHidden x1; Conv.ResetHidden x1; Conv.UpdateHiddenPIN x1
- `library.go` — File.ListMediaStore x1; File.ListOneOneMedia x1; File.PreviewMediaStore x1; File.PreviewOneOneMedia x1; File.RemoveMediaStore x1; File.RemoveOneOneMedia x1
- `links.go` — Friend.GetProfile x1; Friend.SearchByUsername x1; Group.GetInfoByLink x1; Group.GetInfoByLinkAll x2; Group.JoinByLink x2; Group.SendLink x1; Message.ParseLink x1; Message.RenewLink x1; Message.ScanURL x1; Message.SendLink x1; Profile.ConvertOAIDs x1; Profile.GetOAInfo x1
- `local_data.go` — file.Close x1; file.Name x2; file.Sync x1
- `login.go` — Auth.LoginQR x1
- `member_profiles.go` — Profile.GetGroupMembers x1; Profile.GetMiniProfiles x2; Profile.GetProfilesV2 x1
- `message_cards_rich.go` — Board.UpdateEventResponse x1; Group.Invite x1; Profile.GetMiniProfiles x1
- `message_info.go` — Profile.GetMiniProfiles x1
- `mute.go` — Profile.GetMute x1; Profile.SetMute x1
- `offline_reload.go` — Cloud.FetchOldV2 x1; Cloud.FetchRecentV2 x1; Conv.GetLastMsgs x1
- `outbound_activity.go` — Group.GetInfo x2; Group.GetMemberStatus x2; Group.GetStatus x1; Group.MarkDelivered x1; Group.MarkDeliveredV2 x1; Group.MarkSeen x1; Group.MarkSeenV2 x1; Group.Typing x1; Message.GetStatus x2; Message.KeepAlive x1; Message.MarkDelivered x1; Message.MarkDeliveredV2 x1; Message.MarkSeen x1; Message.MarkSeenV2 x1; Message.Typing x1; Profile.DeactiveV2 x2; Profile.PingActive x1
- `paint.go` — file.Close x2; raw.ReadAt x2
- `paste.go` — File.SendPhotoDirect x1
- `phone_sync_mode.go` — Auth.GetServerInfo x1
- `phone_transfer.go` — Auth.ConfirmSyncMsg x1; Cloud.AckDeleteSyncSession x1; Cloud.CancelPullMobileMsg x1; Cloud.DeleteMobileSnapshot x1; Cloud.DisposeSyncV2Session x1; Cloud.DownloadAuthenticatedProgress x1; Cloud.DownloadPC x1; Cloud.GetBackupMsgInfo x1; Cloud.GetCrossDB x1; Cloud.GetPath x1; Cloud.MultiGet x1; Cloud.PullMobileMsg x1; Cloud.RequestMobileWakeUp x1; Cloud.RequestSyncCommand x1; Cloud.RequestSyncMessage x1; Cloud.RequestSyncV2 x1; Cloud.SyncMediaAction x1; Cloud.UploadBackupPC2Mobile x1; Cloud.WakeUpMobileSync x1; Profile.DecryptGID x1; Raw.SendWS x1; conv.PartitionKey x1
- `photo_viewer.go` — message.Card x6; message.Details x1; message.Expire x5; message.Kind x1
- `polls.go` — Board.List x1; Group.GetInfo x6
- `profiles.go` — Conv.GetLastMsgs x1; Friend.GetRelatedGroups x1; Profile.GetFriends x1; Profile.GetLastOnline x1; Profile.GetMe x1; raw.String x1
- `richtext.go` — Group.GetInfo x1
- `right_panel.go` — Board.UpdateEventResponse x1; Conv.GetBlockSharing x1; Friend.GetRelatedGroups x2; Friend.SendRequest x1; Group.GetInfo x3; Group.GetLinkDetail x2; Group.RemoveBlockedMembers x1; Group.ReviewPendingMembers x3
- `sender_profiles.go` — Group.GetInfo x1; Profile.GetAvatar x1; Profile.GetAvatarURL x1; Profile.GetMe x1; Profile.GetMiniProfiles x1
- `session.go` — Auth.CheckHasPassword x1; Auth.CompleteRemoveData x1; Auth.GetActiveCodeSMS x1; Auth.GetActiveCodeVoice x1; Auth.GetActiveCodeZalo x1; Auth.GetCaptcha x1; Auth.GetLoginInfo x1; Auth.GetServerInfo x1; Auth.HasNewMsg x1; Auth.ListActiveDevices x1; Auth.LoginEnterprise x1; Auth.LoginPassword x1; Auth.LoginSession x1; Auth.Logout x1; Auth.LogoutV1 x1; Auth.RefreshSession x1; Auth.RequestLoginPopupV2 x1; Auth.SignUpWithPassword x1; Auth.Update2FA x1; Auth.UpdatePassword x1; Auth.ValidateActiveCode x1; Auth.VerifyPhone x1
- `settings_modal.go` — Friend.ListBlockedV2 x1; Friend.Unblock x1
- `shared_board.go` — Board.CreateFriendBoard x1; Board.CreateOneOne x1; Board.CreateTopicV2 x2; Board.GetReminder x1; Board.ListEventResponses x1; Board.ListFriendBoard x1; Board.ListOneOne x3; Board.ListPage x2; Board.ListPins x5; Board.ListReminders x2; Board.MultiUnpin x1; Board.MultiUnpinFriendBoard x1; Board.PinDirectTextMessage x1; Board.PinTextMessage x1; Board.PinV2 x1; Board.RemoveOneOne x1; Board.RemoveTopic x1; Board.ReorderFriendBoard x1; Board.UnpinV2 x2; Board.UpdateEventResponse x1; Board.UpdateOneOne x1; Board.UpdatePinOrder x1; Board.UpdateTopicV2 x1; Cloud.RangeGetV2 x1; Group.GetHistory x1; Group.GetInfo x1
- `social.go` — Friend.Accept x1; Friend.Reject x1; Group.GetInfo x1; Profile.BlockOA x1; Profile.GetOAInfo x1; Profile.UnblockOA x1
- `social_service.go` — Friend.Block x1; Friend.GetProfile x1; Friend.GetRelatedGroups x2; Friend.Remove x1; Friend.SearchByUsername x1; Friend.SendRequest x1; Friend.Unblock x1; Friend.UndoRequest x1; Friend.UpdateCloseFriend x1; Group.Create x1; Group.GetInfo x1; Group.Invite x1; Group.MultiInvite x1; Group.UpdateInfo x1; Profile.DeleteAvatars x1; Profile.GetMe x1; Profile.GetProfilesV2 x1; Profile.ListAvatars x1; Profile.ReuseAvatar x1; Profile.SetStatus x1; Profile.Update x1; Profile.UploadAvatar x1
- `stickers.go` — Group.SendSticker x1; Message.SendSticker x1; Sticker.GetCategoryDetail x2; Sticker.GetCategoryStickerDetail x2; Sticker.GetDetail x5; Sticker.GetEffect x1; Sticker.GetSuggestion x1; Sticker.ListAIStickers x1; Sticker.ListCategories x1; Sticker.ListCategoriesV2 x1; Sticker.ListEffects x1; Sticker.ListPersonalized x4; Sticker.ListRecommended x1; Sticker.Search x1; Sticker.SuggestKeywords x1; Sticker.SuggestStickers x1; Sticker.UpdatePersonalized x1
- `sync.go` — Board.ListFriendBoard x1; Board.ListPins x1; Board.PinDirectTextMessage x1; Board.PinTextMessage x1; Board.UnpinDirectMessageTopic x1; Board.UnpinMessageTopic x1; Conv.AddUnreadMark x1; Conv.ListPinned x1; Conv.RemoveUnreadMark x1; Conv.UpdatePinnedV2 x1; Group.DeleteConversation x1; Group.DeleteMsg x1; Group.GetStatus x2; Group.Mention x1; Group.MultiUndo x1; Group.Quote x1; Group.React x1; Group.SendContact x1; Group.SendText x1; Group.Typing x1; Group.Undo x1; Message.Delete x1; Message.DeleteConversation x1; Message.GetStatus x2; Message.MultiUndo x1; Message.Quote x1; Message.React x1; Message.SendContact x1; Message.SendText x1; Message.Typing x1; Message.Undo x1; Profile.GetMiniProfiles x2; group.StripGroupPrefix x3; raw.String x2
- `sync_v2_proto.go` — Message.Attach x1; Message.Mention x1; Message.Message x1; Message.MessageStatus x1; Message.MetaData x1; Message.Partition x1; Message.Properties x1; Message.Quote x1; Message.Reference x1; Message.SyncChunk x4
- `text.go` — file.Stat x1
- `timeline.go` — Friend.Accept x1; Friend.UndoRequest x1
- `todo_workspace.go` — Board.AckDingTodo x1; Board.DeleteTodo x1; Board.DingTodo x1; Board.ListTodos x1; Board.UpdateTodoStatus x1; Group.GetInfo x1
- `unread.go` — Conv.AddUnreadMark x1; Conv.GetLastSeen x1; Conv.GetUnreadMarks x1; Conv.ListSuggested x1; Conv.RemoveUnreadMark x1; raw.String x2
