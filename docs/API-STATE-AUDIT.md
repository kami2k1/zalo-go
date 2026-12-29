# Các khác biệt về dữ liệu và trạng thái

Trừ mục đối chiếu 26.12.20, các số dòng dưới đây trỏ tới bản 26.10.20 của `compact-app-pc.pretty.js` do người phát triển chuẩn bị từ Zalo PC. Các offset là vị trí trong `main-startup.e7df64fe0566d4b30368.js`. Đổi bản PC có thể làm thay đổi vị trí. Không cần các tệp tham chiếu này để biên dịch ứng dụng.

## Xóa lịch sử và rời nhóm

- **Xóa hội thoại** dùng `objDel` với người gửi ở tin cuối, `cliMsgId` của tin đó và `globalMsgId` lấy từ `msgId` của bản tin gốc. Mốc phân trang cũng có tên gần giống nhưng có thể mang giá trị khác. Mã lệnh thường là 11778 và 11835, nhánh mã hóa là 16010 và 16110. Xem dòng 858478–858508, 580839–580850, 601853–601963 và 533261.
- Ghi mốc xóa vào kho để lịch sử trả chậm, đồng bộ từ điện thoại hoặc mở lại ứng dụng không đưa tin đã xóa trở lại. Giữ các tin đến sau mốc đó và giữ người dùng trong danh bạ. Kiểm tra bằng `TestDeleteConversationThroughConfirmationAndTransport`, `TestDeleteHistorySurvivesRestartAndDelayedPages` và `TestPhoneImportDoesNotRestoreClearedConversation`.
- **Rời nhóm** đọc lại vai trò, kiểm tra người kế nhiệm nếu cần chuyển trưởng nhóm và gọi lệnh 11189. Khi thành công, đóng cửa sổ riêng, bỏ ghim, xóa lịch sử tới lúc rời và loại nhóm khỏi danh sách. Hủy hoặc máy chủ từ chối thì giữ nguyên hội thoại. Sự kiện bị loại khỏi nhóm không tự kích hoạt thao tác xóa lịch sử chủ động. Xem dòng 123891–124066, 124139–124246, 573771–573785, 599526–599535 và `TestGroupLeaveFromPanelAndRestart`.

## Đã xem, chưa đọc và cảm xúc

- Tin đến chỉ được đánh dấu đã xem khi cửa sổ có tiêu điểm thực sự hiển thị tin mới nhất. Khôi phục một tab hoặc tự chuyển sang nhóm kế tiếp chưa đủ. Cửa sổ chính nhường quyền hiển thị và soạn thảo cho cửa sổ riêng. Dòng 636881–636944 là màn hình chuyển qua lại. Kiểm tra bằng `TestMainInactiveWhileChildOwnsConversation` và `TestReadOnlyAfterFocusedPresentation`.
- `get-last-seen` đọc mốc từ thiết bị khác. Chỉ nhận `lastMsgId` của đúng hội thoại đã hỏi, bỏ qua hội thoại con. Với tin đi, biên nhận có mã tin chỉ tác động tới mốc đó. Chỉ xét thời gian nếu thiếu mã. Danh sách người xem trong nhóm là mã thành viên. Xem dòng 662296–662339, 385783–385795 và 385861–385893.
- Đã xem cảm xúc và đã xem tin nhắn là hai sự kiện khác nhau. Dùng WS 614 cho cảm xúc và WS 577 cho tin nhắn. Đối chiếu dòng 377686–377690, 576975–576982, 599294–599304, 599792–599810, 602362–602370, 711023. Xem `TestVisibleReactionReceiptIsNotAnOrdinarySeen` và `TestPreviewReactionClearCannotClearUnreadMessages`.

## Soạn và chia sẻ

- **Gợi ý sticker** đối chiếu cả cụm từ với từ điển `word_search` và cấu hình `sugg_sticker`. Không lấy từ cuối rồi gửi mọi bản nháp lên máy chủ. Mặc định chờ 250 ms và giữ tối đa chín kết quả. Cả hai giá trị lấy theo cấu hình tài khoản nếu máy chủ cung cấp. Kết quả cũ bị loại. Dải gợi ý cao 88 px và cuộn ngang được. Tắt khi đang gõ IME, đang trả lời, có nhiều dòng, bị chặn hoặc không đủ điều kiện. Xem dòng 795620, 796058–796084, 598889–598905, 698844–698871, 698919–698928, 574773–574805 và `sticker_suggestion_test.go`.
- **Sao chép** theo đúng chữ, số điện thoại, email hoặc liên kết dưới con trỏ. Khi bôi đen văn bản, menu bỏ lệnh sao chép toàn bộ tin trùng chức năng. Dòng 8172–8208, 8275–8331, 222614–222624, 469249–469306.
- **Chia sẻ** dùng hộp thoại trong cửa sổ gửi. Lọc theo người nhận hợp lệ, nhãn đã chọn và giới hạn `forward_conv_limit`. Giữ mô tả theo tùy chọn, giới hạn ghi chú theo byte UTF-8. Dòng 199313–199410, 199681–199719, 200077–200085, 200252–200315, 200429–200459 và 201195–201271.
- **Bắt đầu hội thoại** chỉ hiện thẻ hồ sơ khi đủ điều kiện. Ảnh bìa lấy từ trường `f.cover` trong danh sách bạn bè. Các ảnh khác lấy từ `/api/social/profile/extra` lệnh 11864, giới hạn ba ảnh, tránh lấy lại khi vẽ và không nhận thao tác của hội thoại trước. Dòng 26725–26767, 15707–15759, 601438–601446 và 674119–674148.

## Đồng bộ qua điện thoại

- **V1** tách `cfTimeout` và `waitDbTimeout`. Sau xác nhận có thể nhận dữ liệu qua `get_crossdb` hoặc `syncmsg_info`. Dòng 27840–27877, 341740–341746, 601794–601829 và các offset 661633, 662382, 716591.
- **V2** khởi tạo qua WS 590. Truy vấn cuộc trò chuyện và truy vấn tin có giới hạn và độ ưu tiên riêng. Chia tối đa 30 phân vùng mỗi yêu cầu tin nhắn. Xác nhận hoặc dọn phiên bằng WS 591 và đánh thức bằng WS 592. Mã 5 cho phép bỏ qua bước xác nhận. Dữ liệu đến sau sự kiện `upload_batch`. Dòng 167711–167782, 711031–711040 và các offset 2461910–2463400, 2506860–2511600.
- **Mở lại sau khi văng** kiểm tra trạng thái lưu trên máy. Nếu tin đã ghi, ứng dụng chỉ gửi lại xác nhận còn thiếu. Nếu gián đoạn trước đó, kiểm tra việc dọn phiên cũ trước khi cho thử lại. Xem `TestRecoverOrphanedActiveV2SessionDisposesAndShowsRetry`, `TestLastPhoneResultIsLocalAndCanBeInspectedAfterRestart` và `TestStartupRecoveryIsAsyncRetainsFailedCleanupAndCanRetry`.

## Đối chiếu 26.12.20

- **Rời nhóm** đọc `/api/group/getgi/v2` trước khi đề nghị xác nhận. HTTP 200 vẫn có thể chứa mã nghiệp vụ 161 (nhóm không tồn tại) hoặc 164 (không còn là thành viên). Chỉ gỡ mục cũ nếu phản hồi khớp mã nhóm và tài khoản chưa gia nhập lại trong lúc chờ. Đối chiếu dòng 75130, 239648–239651, 650555–650561, 651451–651460 và 740072–740080. Xem `TestUnavailableGroupPreviewNeverLeavesOrDeletes` và `TestUnavailableGroupInfoClickSDL`.
- **Danh sách nhóm** dùng mã từ `getlg/v4` để chọn mục cần kiểm tra. Thiếu tên hoặc ảnh từ `getmg-v2` không làm gián đoạn bước này. Khi F5 hoặc đồng bộ điện thoại trả thêm lịch sử, ứng dụng kiểm tra những mục mới trong lần lưu danh sách kế tiếp. Bỏ qua phản hồi cũ nếu đã nhận danh sách mới. Xem `TestUnavailableGroupNameLookupDoesNotGateMembership` và `TestUnavailableGroupArrivesAfterDirectoryScan`.
- **Tin cũ** dùng cả mã tin và mã toàn cục để đi từ bảng ghim tới đúng dòng. Bỏ qua kết quả về muộn khi người dùng đã đổi cuộc trò chuyện. Với My Documents, kiểm tra lại mốc xóa và thu hồi trước khi hiển thị trang cũ. Xem `TestQAPinJumpMatchesGlobalMessageIDAndKeepsBoardState` và `TestMyDocumentsOlderPageDropsLateHistoryAfterClear`.
- **Sticker** ở cửa sổ riêng dùng từ điển và cài đặt giống cửa sổ chính, với bản nháp và lựa chọn độc lập. Khi máy chủ chỉ gửi ảnh tĩnh xem trước, ứng dụng lấy chi tiết để phát các khung hình nếu có. Xem dòng 315814, `TestPopoutSuggestionIsolatedSDL` và `TestLiveStickerSuggestionMotionReadOnly`.

- Bản renderer đã định dạng, dòng 653719–653742 và 654267–654285, tách lời gọi lấy tin mới và lấy mốc người dùng đã đọc. Các lệnh này không gửi biên nhận. Lời gọi `/api/subtab/seen` cũng chỉ cập nhật chấm báo trên thẻ tương ứng. Xem `chat_tabs.go` và `TestSubtabSearchAndForegroundDoNotClearRows`.
- `main-startup` tại 733113–733865 giới hạn việc thử lại khi tải gói V1. Ở 2761717–2763392, V2 tách thông báo trạng thái với `upload_batch`. Mã 5 có thể xuất hiện khi số byte nhận được vẫn bằng 0.
- `shared-worker` tại 284535–287040 lọc phiên V2 cũ theo thời gian 24 giờ, giữ trạng thái khi chưa xác nhận đóng và dùng lý do hủy của người dùng cho phiên đọc lại từ đĩa. 289183–290890 xử lý tín hiệu điện thoại, 295022–297750 tạo yêu cầu và nhận từng gói. Máy tính giữ kết quả V1 và V2 riêng để người dùng xem lại. Lịch sử này không mở kết nối với điện thoại. Phiên đã lưu tin và chỉ còn thiếu xác nhận hoàn tất đi theo nhánh riêng.
- Luồng nhận dữ liệu đã có kiểm thử mô phỏng. Riêng các thao tác đọc hồ sơ, danh sách nhóm, mốc chưa đọc, lịch sử gần nhất và gợi ý sticker đã được thử trên phiên đăng nhập thật. Không đưa phản hồi cá nhân vào kho. Xem thêm [bảng theo màn hình](API-SCREEN-AUDIT.md) và [giới hạn khi đồng bộ](DESKTOP-SYNC-CALL-REVIEW.md).

### Kiểm tra giao diện rời nhóm bằng phiên đã lưu

Chỉ bật kiểm tra này trên tài khoản bạn được phép sử dụng, trong một cửa sổ PowerShell riêng. Thay tên mẫu bằng tên nhóm có trong danh sách trên máy.

```powershell
$env:TEST_GPU='1'
$env:SDL_AUDIODRIVER='dummy'
$env:LIVE_ACCOUNT_READ_PROBE='1'
$env:LIVE_GROUP_PREVIEW_NAME='Tên nhóm cần kiểm tra'
$env:LIVE_GROUP_PREVIEW_VISIBLE='1'
go test -count=1 -run '^TestLiveGroupDeparturePreviewReadOnly$' -v .
```

Bài thử mở kho ở chế độ chỉ đọc, dùng danh sách riêng trong bộ nhớ và chỉ cho phép ba API đọc thông tin nhóm. Với nhóm còn hoạt động, bài thử dừng ở bước hủy xác nhận. Với nhóm không còn tồn tại, bài thử kiểm tra việc gỡ mục khỏi danh sách trong bộ nhớ. Lệnh rời nhóm và chuyển quyền chỉ được thử với máy chủ mô phỏng.
