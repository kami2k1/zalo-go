# Ảnh trong chat và cửa sổ xem ảnh

## Lượt rà ngày 31/12/2026

- [Trình xem ảnh](../internal/desktop/photo_viewer_identity_test.go) vẫn chọn đúng mục khi URL của album thay đổi và khi hai tin dùng cùng ảnh thu nhỏ. Kiểm tra màu pixel sau khi chuyển nhanh giữa hai ảnh có vùng trong suốt, dọn texture theo thứ tự, dùng lại ảnh HD đang tải hoặc đã có.
- [Bản xem trước](../internal/desktop/photo_square_tile_test.go) vẽ nguồn hiện có trong lúc tải phiên bản rõ hơn. [Kiểm tra thư viện](../internal/desktop/library_thread_test.go) không lấy nhầm ảnh của nhóm khác trong cùng kết quả.
- [Ảnh đang xử lý](../internal/desktop/photo_processing_test.go) chỉ thử lại trong cửa sổ thời gian được phép và khi ảnh còn trên màn hình. [Cấu hình tài khoản](../internal/desktop/photo_processing_config_test.go) có thể thay đổi thời hạn, khoảng chờ và số lần thử. Nguồn cũ đã hết hạn vẫn có thể không xem được.
- [Kiểm thử video cục bộ](../internal/desktop/call_desktop_decode_test.go) dùng H.264 giả lập để kiểm tra cả hai mép khung chia sẻ và vạch rộng hai điểm ảnh. [Cửa sổ nhỏ](../internal/desktop/call_video_frames_test.go) kiểm tra dải sáng với khung trắng, đen và ba màu cơ bản. Chưa đo chất lượng đầu nhận trên thiết bị khác.

- [Ảnh HD khi đã mở ảnh thường](../internal/desktop/photo_viewer_refresh_hd_test.go) tái hiện đường dẫn HD hết hạn. Với máy chủ thử nghiệm, lần bấm HD tiếp theo phải nâng ảnh từ 80 lên 640 pixel và giữ mức phóng 275%. Trường hợp chỉ đổi thumbnail, sai mã, khác tác giả hoặc khác hội thoại không được dùng để đổi nguồn.
- [Duy trì nguồn ảnh](../internal/desktop/photo_source_continuity_test.go) kiểm tra khi trang tải lại thiếu một số biến thể, khi cùng ảnh nhận được địa chỉ mới và khi dữ liệu cũ đến sau sự kiện xóa.
- [Cuộn My Documents](../internal/desktop/document_view_duplicates_test.go) kiểm tra bản chính nằm ở trang kế tiếp, bản tạm ở rìa danh sách và hai tệp khác nhau có cùng mã thiết bị. Kiểm thử giữ cả bản gốc trong kho.
- [Gợi ý sticker](../internal/desktop/sticker_suggestion_recovery_test.go) kiểm tra thiếu dữ liệu chuyển động khi dùng bộ đệm từ khóa và tải lại ảnh xem trước. Dữ liệu thực tế phụ thuộc bộ sticker được máy chủ trả về.

## Lượt rà ngày 30/12/2026

- [Tin đơn và album](../internal/inbox/photo_sources_regression_test.go) giữ riêng nguồn thường, HD và gốc nếu máy chủ cung cấp đủ. [Kho ảnh](../internal/desktop/library_refresh_test.go) cũng giữ nguồn gốc khi làm mới. Nguồn thiếu hoặc trùng không tạo thêm một mức ảnh.
- [Ảnh xem trước khi chờ ảnh gốc](../internal/desktop/photo_placeholder_test.go) kiểm tra từng khung hình trong chat và kho ảnh. Nếu các nguồn đầu đã lỗi nhưng ảnh gốc còn đang tải, ô ảnh vẫn giữ bản xem trước. Khi tất cả nguồn đã lỗi, ứng dụng hiện trạng thái lỗi để thử lại.

- [Mở, xoay và thử lại ảnh](../internal/desktop/photo_viewer_parity_test.go) kiểm tra ảnh nhỏ giữ đúng kích thước ban đầu. Ảnh thu nhỏ lưu trong ô chat không được dùng để che lỗi tải ảnh lớn. Nhấp vào biểu tượng lỗi để thử lại khi nguồn chưa hết hạn.
- [Dải ảnh quanh tin đang mở](../internal/desktop/photo_neighbors_test.go) dùng hội thoại gốc sau khi đổi chat. Việc quét chạy ở nền theo hai hướng và có giới hạn thời gian 2,5 giây. Đã thử khoảng cách hơn 540 tin chữ, nhiều ảnh cùng mili giây và ảnh bị xóa khi đang xem. Xóa riêng chuyển sang ảnh kế tiếp còn xem được hoặc ảnh trước nếu đã ở cuối. Thu hồi và hết hạn đóng ảnh. Chưa bảo đảm tìm đủ mọi ảnh trên ổ chậm.
- [Nhận dạng chữ](../internal/desktop/photo_ocr_test.go) phụ thuộc cờ tài khoản và bộ nhận dạng sẵn có trên máy. Thử Windows.Media.Ocr với ảnh mẫu, kiểm tra vùng chọn từ khi xoay ảnh, đổi ảnh trong khi đang quét và thu hồi quyền xem. Có thể dùng Tesseract cục bộ. Chất lượng phụ thuộc bộ nhận dạng và dữ liệu ngôn ngữ đã cài.
- [Kho ảnh và bảng thông tin](../internal/desktop/library_paging_test.go) dùng mốc riêng cho máy chủ và dữ liệu cục bộ. Bộ lọc người gửi dựa vào mã tài khoản. Kiểm tra tính liên tục qua ba trang có cùng thời điểm, trang đầu toàn ảnh ẩn và trường hợp người gửi chỉ xuất hiện ở trang sau.

- Ảnh đã được người dùng lưu có thể hiển thị sau khi mở lại ứng dụng. Chỉ mục gắn với tài khoản, hội thoại, mã tin và thời điểm. Chương trình kiểm tra quyền hiển thị tin, nhận dạng tệp và nội dung trước khi dùng lại. Không quét thư mục ảnh của người dùng.
- Ô ảnh và cửa sổ xem thử cả nguồn gốc trước khi chỉ còn ảnh thu nhỏ. Nếu máy chủ trả về 404 hoặc lỗi tạm thời, người dùng có thể thử lại. Chỉ hiện hết hạn khi các nguồn khả dụng đều báo 410.
- [Test khôi phục và thao tác trên SDL](../internal/desktop/photo_timeline_failure_test.go) kiểm tra ba ảnh đã lưu khi mở lại với 0 yêu cầu mạng. [Test chỉ mục](../internal/desktop/photo_saved_index_test.go) kiểm tra ảnh bị thay thế, sai tài khoản và tin đã thu hồi. Kết quả với ảnh mẫu không bảo đảm nguồn ảnh cũ trên máy chủ còn truy cập được.

## Kiểm tra trước đó

Kiểm tra trên Windows với SDL2, Go 1.27.1 và core công khai `7583560`. Đối chiếu hành vi với Zalo PC 26.12.20. Các số đo bên dưới dùng dữ liệu mẫu. Thời gian vẽ phụ thuộc máy và trình kết xuất.

## Cách tái hiện

| Thao tác | Kết quả cần giữ | Bài kiểm thử |
| --- | --- | --- |
| Để nhiều ảnh cùng hiện trên màn hình | Các ảnh đang nhìn thấy được giữ qua lần vẽ tiếp theo. Ảnh đã cuộn xa nhường chỗ cho ảnh mới. | `TestPhotoVisibleSetDoesNotRotate`, `TestPhotoFastScrollPrioritizesCurrentViewport` |
| Cuộn xuống hai lần trong album 112 ảnh rồi cuộn ngược | 32–36 ô hiện đúng màu tại mỗi vị trí. Số ảnh khác nhau đã tải lần lượt là 32, 40, 48, 48 và 48. | `TestPhotoAlbumFrameStaysCompleteSDL` |
| Mở ảnh trong lúc đang tải, phóng to, đóng cửa sổ con | Ảnh mẫu 994 × 187 giữ đúng tỷ lệ. Nếu có sẵn đủ độ phân giải thì một lượt tải phục vụ cả chat và cửa sổ xem. Khi liên kết HD hết hạn, thử nguồn thường. | `TestPhotoViewportClickZoomCloseSDL` |
| Xem ảnh ngang 994 × 187 trong ô vuông 98 px | Ở tỷ lệ màn hình 100% và 125%, cạnh ngắn sau khi giải mã lần lượt là 108 và 132 px. Bản trước chỉ giữ 36 px rồi phóng to. | `TestPhotoSquareTilePhysicalCrop`, `TestPhotoSquareTileTinySourcesSettleBeyondIdleLimit` |
| Cuộn qua ảnh có dữ liệu xem trước nhúng | Ảnh tạm hiện trong lúc tải. Khi ảnh chính tới, khung chat và bảng ảnh đổi sang đúng điểm ảnh của ảnh chính. Chỉ phát một yêu cầu tải. | `TestPhotoInlinePlaceholderReplacedSDL`, `TestEmbeddedPhotoProfiles` |
| Mở ảnh động WebP hoặc ảnh chụp bằng điện thoại | Ô ảnh động chỉ cần khung hình đầu. Cửa sổ xem phát ảnh động trong giới hạn bộ nhớ. Ảnh tĩnh 4032 × 3024 tạo đúng ô 192 × 144. | `TestPhotoAnimatedWebPReadsOneFrameForGrid`, `TestPhotoAnimatedWebPFirstFrameAndViewer`, `TestPhotoPhoneSizePreviewBounded` |
| Mất mạng khi nâng lên HD rồi bấm thử lại | Giữ ảnh và mức thu phóng đang xem. Phân biệt lỗi truy cập, thiếu ảnh và lỗi tạm thời của máy chủ. Khi vẽ lại, dải ảnh nhỏ không tự gửi lại cùng yêu cầu đã lỗi. | `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL`, `TestPhotoViewerFailureHTTPAndRetry` |
| Lưu ảnh, đóng ảnh rồi mở lại trong cùng phiên | Ưu tiên tệp đã lưu của chính nguồn ảnh đó. Khi đổi tài khoản hoặc thay nội dung tệp thì không dùng lại bản cũ. | `TestPhotoSavedSessionDownloadReuseAndIsolation`, `TestSavedPhotoCacheRejectsChangedFile` |
| Kho máy chủ trả đường dẫn mới | Chỉ ghép vào đúng tin, giữ lời nhắn, thông tin album và các trường cục bộ. Tôn trọng thu hồi, xóa và thời hạn. | `TestLibraryRefreshPhotoPreservesLocalDetails`, `TestLibraryRefreshPhotoRejectsIdentityConflict`, `TestLibraryRefreshPhotoHonorsTombstones` |
| Đổi kích thước, thu hồi hoặc để ảnh tự hết hạn | Bố cục được tính lại. Ảnh vừa hết hạn không xuất hiện lại khi rê chuột. | `TestPhotoAlbumTimelineRepaintSDL`, `TestTimelineAlbumExpiryWithoutNewMessage` |
| Bấm vào ảnh con qua tìm kiếm hoặc tin ghim | Cuộn tới đúng ô trong album. Kết quả trả về muộn chỉ có hiệu lực với hội thoại đã yêu cầu. | `TestAlbumJumpPinnedSearchAndUnreadSDL`, `TestAlbumJumpLateResultCannotReplaceOtherChat` |
| Mở ảnh từ bảng thông tin rồi đổi hội thoại | Danh sách ảnh, tiêu đề, cảm xúc và thao tác giữ đúng hội thoại gốc. | `TestRightPanelMediaNavigationSDL`, `TestPhotoViewerNeighborsStayInOriginalThread` |
| Chọn ảnh trong tin nhắn nhanh | Kiểm tra ảnh gốc, nguồn thay thế và phản hồi của máy chủ khi tạo hoặc cập nhật mẫu. | `TestQuickMsgTemplateCreateAndReplacePhotoSDL`, `TestQuickMsgPhotoSelectionAndSendSDL`, `TestQuickMsgReceiptTargetsAndPersistence` |
| Mở lại sau khi mất mạng và nhấn F5 | Lượt chờ kết nối được gộp lại. Mốc đọc từ thiết bị khác vẫn còn sau khi mở lại. | `TestF5RetryTerminalHistorySDL`, `TestF5RemoteReadSurvivesRestart`, `TestF5QueuedAtReconnectUsesOnePass` |

Trước khi sửa, giới hạn số ảnh trong bộ nhớ có thể loại chính ảnh đang hiển thị. Với 57 ảnh bo góc, chỉ 48 ảnh được giữ lại và có 108 lần tạo lại trong 5 lần vẽ tiếp theo. Sau khi sửa, `TestPhotoRoundedTexturesStableSDL` giữ đủ 57 ảnh và không tạo lại ảnh nào. Giới hạn dọn bộ nhớ vẫn áp dụng với ảnh ngoài màn hình.

Trong `TestPhotoAlbumTimelineRepaintSDL`, khung chat 1080 × 720 có 20 ảnh đang nhìn thấy. Khi giữ nguyên trang 112 ảnh, thời gian trung bình của 10 lần vẽ giảm từ 12,7 ms xuống khoảng 3,4 ms mỗi lần. Dung lượng cấp phát giảm từ 1,44 MiB xuống 0,08 MiB mỗi lần. Đây là tổng cấp phát trong lúc vẽ. Mức sử dụng CPU và RAM của cả chương trình khi đồng bộ cần được đo riêng.

## Giới hạn và nguồn ảnh

- Ảnh tĩnh JPEG, PNG tối đa 8 bit mỗi kênh và WebP thông thường có thể dùng đường xử lý ảnh lớn, tối đa 16 MiB, 8192 px mỗi chiều và 24 triệu điểm ảnh. Mỗi thời điểm chỉ có một lượt giải mã ảnh xem trước lớn. Giới hạn ảnh đại diện và số điểm ảnh của ô hiển thị vẫn giữ nguyên.
- Nguồn JPEG XL trên CDN dùng nhánh JPEG tương thích của PC khi không có bộ đọc JPEG XL. Không sửa đường dẫn phiên mã hóa. Mã 403 hoặc 404 tự nó chưa đủ để kết luận đã hết hạn. Mã 410 báo tệp không còn khả dụng.
- Bản xem trước nhúng chỉ giúp đỡ trống khi chờ. Ứng dụng ghi nhớ tối đa 128 tệp ảnh đã lưu thành công trong phiên và kiểm tra lại nội dung trước khi mở. Không quét thư mục tải xuống hoặc tự tạo bản sao mới trên đĩa.
- Số tin đã nhập qua đồng bộ khác với số tệp ảnh còn tải được. Trong JS PC 26.12.20, xem dòng 248668–248670 và 372856 về tùy chọn tải sau khi nhập, 408424–408473 về JPEG XL, 619833–619854 và 733353–733485 về tệp cục bộ, các nguồn ảnh và bản sao ZCloud. Zalo Go chưa tự lấy bản sao từ kho ZCloud trả phí. Kho ảnh máy chủ của nhóm và My Documents chỉ dùng khi tài khoản hỗ trợ.

## Chạy lại trên Windows

Chạy `build.ps1` để chuẩn bị thư viện SDL2 và kiểm tra toàn bộ. Có thể chạy riêng các bài liên quan từ thư mục dự án.

```powershell
$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
$env:TEST_GPU = '1'
$env:SDL_AUDIODRIVER = 'dummy'
go test -c -o dist/ui-check.exe ./internal/desktop
& .\dist\ui-check.exe '-test.run=^Test(Photo|EmbeddedPhoto|SavedPhoto|Library|Album|Timeline|RightPanel|QuickMsg|F5)' '-test.v' '-test.count=1'
```

Các bài trên dùng máy chủ giả lập, ảnh mẫu và cửa sổ SDL ẩn. Hai bài đọc ảnh đã gửi trên tài khoản thật cần bật riêng. `TestLivePhotoQualityReadOnly` chọn một ảnh theo phút gửi. `TestLivePhotoLibraryReadOnly` kiểm tra tối đa 36 ảnh trong hội thoại đã chọn. Báo cáo tách số ảnh hiển thị, số ảnh không lấy được từ máy chủ và số ảnh nhận được nhưng không hiện. Đặt `LIVE_PHOTO_REQUIRE_ALL=1` khi cần kiểm tra mọi ảnh đều truy cập được. Không đưa phiên đăng nhập, tệp tin nhắn, đường dẫn ảnh ký số hoặc ảnh thật vào báo cáo kiểm thử.
