# Kiểm tra từng màn hình với Zalo PC

## Lượt rà ngày 30/12/2026

Xem [bản đồ từng file JS](../map.md), [tra ngược từ Go](JS-GO.md) và [các đoạn đã đọc](JS-EVIDENCE.md). Lượt chạy với core `24c9a5e` tìm thấy cả 426 đường dẫn trong 76 file JS của pc-dist 26.12.20. Trong 435 lời gọi, 429 khớp phương thức và mã lệnh ở mức phân tích tĩnh. Sáu lời gọi còn thiếu bằng chứng về phương thức HTTP. Bảng [API-CONTRACTS.tsv](API-CONTRACTS.tsv) ghi chi tiết từng dòng. Với `/api/znoise`, luồng V1 dùng POST của `getnuid`. GET của `getNoisedUids` thuộc luồng khác.

Trong 435 lời gọi, có 352 nơi gọi trực tiếp từ ứng dụng, 34 qua hàm trung gian của core, 15 có ứng viên qua interface và 34 chưa xác định được nơi gọi bằng phân tích tĩnh. Những con số này chỉ cho biết vị trí tham chiếu trong mã nguồn. Việc xác minh tham số, dữ liệu trả về và hành vi trên màn hình cần bài kiểm tra riêng.

- [Ghim hội thoại](../conversation_pins_test.go) kiểm tra thứ tự riêng của hai thẻ, cập nhật từ thiết bị khác và khôi phục sau khi mở lại. Ghim hội thoại và ghim tin trong bảng tin nhóm dùng hai danh sách khác nhau.
- [Gợi ý GIF](../sticker_suggestion_gif_test.go) kiểm tra cả trường hợp không có sticker, giao diện chat chính và cửa sổ tách. Core giữ đúng kiểu của `contentId` khi máy chủ có trả trường này.
- [Thẻ Zinstant V1](../internal/inbox/zinstant_pc_test.go) kiểm tra cách ghép `item`, `pcItem` và `bundle_data`, gồm cả trường hợp `layoutPC` bằng 0. Phạm vi kiểm tra là các trường tĩnh. Mẫu động và chuỗi thao tác của thẻ vẫn cần rà thêm.
- [Phím chụp màn hình](../screenshot_hotkeys_windows_test.go) kiểm tra đăng ký tổ hợp mới, xung đột, giữ tổ hợp cũ và chuyển yêu cầu về đúng cửa sổ. Bài thử dùng bộ đăng ký phím giả lập và SDL ẩn. Chưa xác minh trên hệ thống có hai màn hình vật lý.

## Lượt rà ngày 28/12/2026

Xem [kiểm tra ảnh, album và cửa sổ chat](MEDIA-REGRESSIONS.md) cho lượt sửa sau với core `7583560`. Các số liệu trong bảng dưới được giữ theo phiên bản đã đo.

Rà soát ngày 28/12/2026 trên Windows. Bản tham chiếu là Zalo PC **26.12.20**, client 700. Kiểm thử với core công khai `fe1618d`, tắt `go.work`. Bảng dưới phân biệt việc tìm thấy một lệnh, kiểm tra luồng bằng dữ liệu mẫu và quan sát trên tài khoản thật.

## Từ màn hình tới máy chủ

| Bằng chứng | Kết quả và giới hạn |
| --- | --- |
| Tên đường dẫn | [425/425 đường dẫn của Go](API-ROUTE-CROSSCHECK.tsv) xuất hiện trong 76 tệp JS. Một số tên chỉ nằm trong bảng khai báo. |
| Phương thức HTTP và mã lệnh | Trong [434 lời gọi thuộc 20 nhóm](API-CONTRACTS.tsv), 428 có bằng chứng khớp cả hai. Sáu trường hợp chỉ xác định được mã lệnh. Không suy ra định dạng tham số hoặc quyền tài khoản từ tên đường dẫn. |
| Nơi gọi trong ứng dụng | 350 lời gọi có điểm tham chiếu trực tiếp, 34 qua hàm trung gian của core, 15 có ứng viên qua interface, 35 chưa nối được tới UI bằng phân tích tĩnh. Mỗi dòng ghi vị trí trong Go và JS. |
| Chiều ngược lại | [35 đường dẫn riêng trong renderer](API-RENDERER-ONLY.tsv) gồm các phiên bản khác của API nhóm, đăng nhập, cập nhật phiên, tệp và hồ sơ. Cần kiểm tra điều kiện sử dụng từng nhánh trước khi kết luận thiếu tính năng. |
| Chữ trên màn hình | [1.377 vị trí với 874 nhãn khác nhau](UI-LABELS.tsv). 693 khớp nguyên văn, 19 khác kiểu chữ hoặc dấu câu, 665 cần xem theo ngữ cảnh. Các câu ghép động, dữ liệu tài khoản và mức độ giống nhau về bố cục không đo được bằng phép so này. |
| Kiểm thử đóng gói | Lượt tích hợp có 890 bài đạt, gồm bài tải lớn bằng SDL, và 9 bài bỏ qua. Lượt kiểm tra riêng sau khi sửa phạm vi tải lại có 86 bài đạt. Hai lượt có bài trùng nhau. |
| Tài khoản thật | Đã kiểm tra trạng thái đăng nhập ở hai ứng dụng. Bản Go đọc được hồ sơ, nhóm, bản xem trước, mốc đã xem và một trang lịch sử nhóm khớp bản xem trước. Từ điển và gợi ý sticker trả dữ liệu. Kiểm tra riêng cấu hình phiên bản 694/700 cho kết quả giống nhau về cờ và thời gian chờ trên tài khoản thử. |
| Giới hạn | Chưa thực hiện xóa, rời nhóm, gửi tin hoặc gọi cho người khác trên tài khoản thật. Cần thiết bị nhận để đánh giá hình ảnh, âm thanh và nhiều màn hình vật lý. |

Sáu phương thức HTTP chưa xác nhận thuộc `/api/cm/pc/dl`, `/api/group/sharefile`, `/api/message/sharefile`, `/api/message/giphy/dicts`, `/api/syncmsg/confirm` và `/api/voicecall/requestaudio2video`. Lệnh chia sẻ tệp `sharefile_full` có đường dẫn và mã riêng. Kết quả đối chiếu của lệnh này không chứng minh cách gọi `sharefile`.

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
| Catalog và tiện ích doanh nghiệp | `catalog.go`, `auto_reply.go`, `broadcast.go`, `labels_sync.go` | Product catalog CRUD/photo/card, auto-reply, broadcast, labels | Đã chạy catalog, business and broadcast contract tests |
| Đồng bộ điện thoại V1/V2 | `phone_transfer.go`, `transfer_receive.go`, `transfer_ui.go`, `phone_sync_mode.go` | V1 `/api/message/*` plus syncmsg control, V2 request-sync, WS 590/591/592, ACK/dispose | Mô phỏng nhận gói trễ, đánh thức, từ chối sai phiên, kiểm tra dữ liệu, hủy và khôi phục |
| Router E2EE và wire decoder | `e2ee_router.go`, `sync_v2_proto.go` | E2EE route family, legacy fallback, sync chunk/protobuf decode | Đã chạy E2EE catalog and zproto tests |

## Những khác biệt đã sửa và cách kiểm tra lại

| Thao tác | Hành vi cần giữ | Kiểm thử hoặc mã đối chiếu |
| --- | --- | --- |
| Mở lại, bấm F5, chuyển Ưu tiên và Khác | Tải bù từng vòng, tiếp tục từ mốc đã lưu, tách chấm báo trên thẻ khỏi biên nhận đọc hội thoại | `TestRestartUnreadAndVisibleGroupSeen`, `TestSubtabSearchAndForegroundDoNotClearRows`, `chat_tabs.go` |
| Xem một tin rồi nhận tin mới | Mốc đã xem của tin trước không đánh dấu tin sau. Chỉ gửi biên nhận khi cửa sổ thực sự có tiêu điểm và hiển thị tin cuối. | `TestReadOnlyAfterFocusedPresentation`, `outbound_activity.go`, `internal/inbox` |
| Xóa cuộc trò chuyện | Xác nhận đúng tin cuối, giữ mốc xóa qua lần khởi động và lượt đồng bộ sau. Tin mới hơn vẫn hiển thị. | `TestDeleteConversationThroughConfirmationAndTransport`, `TestDeleteHistorySurvivesRestartAndDelayedPages`, `TestPhoneImportDoesNotRestoreClearedConversation` |
| Rời nhóm, tham gia lại | Chỉ bỏ nhóm sau khi thành công, dọn cả cửa sổ riêng. Bỏ qua sự kiện cũ khi đã vào lại. Kiểm tra quyền tại lúc thực hiện. | `TestGroupLeaveFromPanelAndRestart`, `group_policy.go` |
| Thanh tiêu đề và cửa sổ riêng | Vùng kéo tránh các nút thu nhỏ, phóng to, đóng và khóa. Bấm ô nhập hoặc sticker ở mép trái chỉ tác động cửa sổ riêng. Thanh tiêu đề chat Windows 32 px theo CSS 26.12.20. | `window_caption_test.go`, renderer dòng 135818–135829, 253307–253339, 917043–917136 |
| Cuộn lịch sử | Tính theo pixel, giữ tin đang đọc khi có tin mới, tách con trỏ lịch sử giữa cửa sổ chính và cửa sổ riêng. | `wheel_scroll_test.go`, renderer dòng 22644–22657, 23704–23722 |
| Sticker động | Phát tối đa năm vòng trong dải gợi ý, phát lại khi rê chuột hoặc chọn bằng bàn phím. Ngừng hẹn khung hình khi ẩn. | `sticker_suggestion_motion_test.go`, renderer dòng 31200–31226, 445510–445514, 445556–445568 |
| Gõ nội dung | So cụm từ với từ điển, tôn trọng cấu hình, bỏ kết quả cũ, cuộn gợi ý. Gợi ý thành viên khi nhập @ tách khỏi đề xuất tự động. | `TestStickerSuggestionsRespectAccountTimingAndLimit`, `TestStickerSuggestionNarrowScrollAndSettings`, `TestComposerStickerSuggestionsSDL` |
| Chia sẻ | Hộp chọn người nhận thuộc cửa sổ gửi, lọc người nhận không đủ điều kiện và giới hạn ghi chú theo byte UTF-8. Mở cửa sổ chat riêng là thao tác khác. | `forward_wire.go`, `multiwin_test.go` |
| Tìm kiếm, danh bạ | Tôn trọng PIN của hội thoại ẩn, phân trang lời mời, phân biệt lời mời hết hạn và đang chờ. | `TestContactsPCInvitationPageStatusAndExpiry`, `all_search.go` |
| Kho ảnh và tệp | Phân biệt kho cục bộ và máy chủ, xóa đúng hàng trong kho, không xóa tin nhắn tương ứng. | `TestLibraryServerMediaStoreAPIs`, `library.go` |
| Bình chọn, nhắc hẹn, công việc | Tôn trọng ẩn danh và ẩn kết quả. Không tự bỏ phiếu khi thêm lựa chọn. Kiểm tra lại quyền ghim khi gửi. | `polls.go`, `shared_board.go`, `account_tasks.go` |
| Chụp và gọi | Trả tiêu điểm cho cửa sổ nguồn sau khi chụp, xử lý hủy, phục hồi trạng thái mic khi nhả phím hoặc mất tiêu điểm. | `TestScreenshotPopoutReturnsOnlyToSourceWindow`, `TestScreenshotProtectedWindowsRestoredOnReadFailure`, `calls.go` |
| Gián đoạn khi đang nhập | Kiểm tra thử lại gói V2 thiếu cờ kết thúc, dữ liệu trên đĩa sau khi mở lại, cách lưu khi máy sắp đầy và giao diện khi giao dịch ghi chưa xong. | `transfer_reprepare_test.go`, `transfer_storage_test.go`, `transfer_responsiveness_test.go` |
| Đồng bộ V1, V2 và khôi phục | Ghi riêng kết quả mỗi bản, phân biệt đang chờ với đã tải và đã ghi, thử lại khi gặp lỗi tải tạm thời. | `TestV1PackageRetryMatchesDownloadPhase`, `TestV2BypassSurvivesActivityAndRestart`, `TestPhoneHistorySurvivesProtocolSwitchWithoutLiveSession` |

## Tạo lại bảng đối chiếu

Bản JS tham chiếu và dữ liệu đăng nhập nằm ngoài kho. Các bảng chỉ cần mã nguồn. Chuẩn bị biến `$core` trỏ vào checkout của zalo-api, `$bundle` trỏ vào thư mục pc-dist và `$renderer` trỏ vào bản renderer đã định dạng của cùng phiên bản. Các vị trí dòng trong bảng này dùng Prettier 3.9.10, parser babel và printWidth 120. Đổi bản JS hoặc cách định dạng có thể làm thay đổi số dòng và bằng chứng ghép gián tiếp.

```powershell
$env:GOWORK = 'off'
$startup = (Get-ChildItem -Path "$bundle/lazy/main-startup.*.js" | Select-Object -First 1).FullName
$lang = (Get-ChildItem -Path "$bundle/lazy/lang-vi.*.js" | Select-Object -First 1).FullName
python tools/audit_api.py --core $core --renderer $renderer --startup $startup --bundle $bundle --other-routes docs/API-RENDERER-ONLY.tsv
python tools/audit_ui.py --renderer $renderer --startup $startup --language $lang
```

Xem [trạng thái hội thoại](API-STATE-AUDIT.md) và [đồng bộ, hiệu năng, cuộc gọi](DESKTOP-SYNC-CALL-REVIEW.md) để biết giới hạn của từng phép thử.
