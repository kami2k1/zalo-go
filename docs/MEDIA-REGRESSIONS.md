# Ảnh trong chat và cửa sổ xem ảnh

Kiểm tra trên Windows với SDL2, Go 1.27.1 và core công khai `7583560`. Đối chiếu hành vi với Zalo PC 26.12.20. Các số đo bên dưới dùng dữ liệu mẫu. Thời gian vẽ phụ thuộc máy và trình kết xuất.

## Cách tái hiện

| Thao tác | Kết quả cần giữ | Bài kiểm thử |
| --- | --- | --- |
| Để nhiều ảnh cùng hiện trên màn hình | Các ảnh đang nhìn thấy được giữ qua lần vẽ tiếp theo. Ảnh đã cuộn xa nhường chỗ cho ảnh mới. | `TestPhotoVisibleSetDoesNotRotate`, `TestPhotoFastScrollPrioritizesCurrentViewport` |
| Cuộn xuống hai lần trong album 112 ảnh rồi cuộn ngược | 32–36 ô hiện đúng màu tại mỗi vị trí. Số ảnh khác nhau đã tải lần lượt là 32, 40, 48, 48 và 48. | `TestPhotoAlbumFrameStaysCompleteSDL` |
| Mở ảnh trong lúc đang tải, phóng to, đóng cửa sổ con | Ảnh mẫu 994 × 187 giữ đúng tỷ lệ. Nếu có sẵn đủ độ phân giải thì một lượt tải phục vụ cả chat và cửa sổ xem. Khi liên kết HD hết hạn, thử nguồn thường. | `TestPhotoViewportClickZoomCloseSDL` |
| Đổi kích thước, thu hồi hoặc để ảnh tự hết hạn | Bố cục được tính lại. Ảnh vừa hết hạn không xuất hiện lại khi rê chuột. | `TestPhotoAlbumTimelineRepaintSDL`, `TestTimelineAlbumExpiryWithoutNewMessage` |
| Bấm vào ảnh con qua tìm kiếm hoặc tin ghim | Cuộn tới đúng ô trong album. Kết quả trả về muộn chỉ có hiệu lực với hội thoại đã yêu cầu. | `TestAlbumJumpPinnedSearchAndUnreadSDL`, `TestAlbumJumpLateResultCannotReplaceOtherChat` |
| Mở ảnh từ bảng thông tin rồi đổi hội thoại | Danh sách ảnh, tiêu đề, cảm xúc và thao tác giữ đúng hội thoại gốc. | `TestRightPanelMediaNavigationSDL`, `TestPhotoViewerNeighborsStayInOriginalThread` |
| Chọn ảnh trong tin nhắn nhanh | Kiểm tra ảnh gốc, nguồn thay thế và phản hồi của máy chủ khi tạo hoặc cập nhật mẫu. | `TestQuickMsgTemplateCreateAndReplacePhotoSDL`, `TestQuickMsgPhotoSelectionAndSendSDL`, `TestQuickMsgReceiptTargetsAndPersistence` |
| Mở lại sau khi mất mạng và nhấn F5 | Lượt chờ kết nối được gộp lại. Mốc đọc từ thiết bị khác vẫn còn sau khi mở lại. | `TestF5RetryTerminalHistorySDL`, `TestF5RemoteReadSurvivesRestart`, `TestF5QueuedAtReconnectUsesOnePass` |

Trước khi sửa, giới hạn số ảnh trong bộ nhớ có thể loại chính ảnh đang hiển thị. Với 57 ảnh bo góc, chỉ 48 ảnh được giữ lại và có 108 lần tạo lại trong 5 lần vẽ tiếp theo. Sau khi sửa, `TestPhotoRoundedTexturesStableSDL` giữ đủ 57 ảnh và không tạo lại ảnh nào. Giới hạn dọn bộ nhớ vẫn áp dụng với ảnh ngoài màn hình.

Trong `TestPhotoAlbumTimelineRepaintSDL`, khung chat 1080 × 720 có 20 ảnh đang nhìn thấy. Khi giữ nguyên trang 112 ảnh, thời gian trung bình của 10 lần vẽ giảm từ 12,7 ms xuống khoảng 3,4 ms mỗi lần. Dung lượng cấp phát giảm từ 1,44 MiB xuống 0,08 MiB mỗi lần. Đây là tổng cấp phát trong lúc vẽ. Mức sử dụng CPU và RAM của cả chương trình khi đồng bộ cần được đo riêng.

## Chạy lại trên Windows

Chạy `build.ps1` để chuẩn bị thư viện SDL2 và kiểm tra toàn bộ. Có thể chạy riêng các bài liên quan từ thư mục dự án.

```powershell
$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
$env:TEST_GPU = '1'
$env:SDL_AUDIODRIVER = 'dummy'
go test -c -o dist/ui-check.exe .
& .\dist\ui-check.exe '-test.run=^Test(Photo|Album|Timeline|RightPanel|QuickMsg|F5)' '-test.v' '-test.count=1'
```

Các bài trên dùng máy chủ giả lập, ảnh mẫu và cửa sổ SDL ẩn. Bài đọc ảnh thật cần bật riêng và chọn đúng một ảnh đi. Không đưa phiên đăng nhập, tệp tin nhắn, đường dẫn ảnh ký số hoặc ảnh thật vào báo cáo kiểm thử. Kết quả thực tế phụ thuộc vào độ phân giải mà máy chủ còn cung cấp.
