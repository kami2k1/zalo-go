# Kiểm tra đồng bộ, cuộc gọi và chụp màn hình trên Windows

**Bản mặc định trên Windows** là `native-20261220T151733Z`. Mở `dist/ZaloGo.cmd` hoặc `dist/windows/ZaloGo.exe`. Tệp `dist/ZaloGo.exe` ở thư mục trên là bản cũ. Các thay đổi nằm ở cả `zalo-go` và core `zalo-api`. Chưa có bằng chứng cho thấy quá trình làm sạch JS gây ra những lỗi này.

## Tải bù khi mở lại và theo dõi đồng bộ

- Khi đăng nhập lại, core yêu cầu các sự kiện tiếp theo từ mốc đã lưu trên PC. Trước đây, nếu máy chủ thông báo một mốc mới hơn, core có thể nhảy qua các sự kiện trong thời gian PC tắt. Đối chiếu hàm `doGetOffline` trong `study/renderer/compact-app-pc.pretty.js` dòng 184019–184050.
- Khi hàng đợi bị tràn, app giữ mốc trước khi tràn và đọc danh sách nhóm trong trường `grids` của `/api/conv/cm/grOfl`. Có thể đối chiếu với `getGroupHasMessageOffline` và `getGroupsHaveMessageOffline` trong tệp `main-startup.e7df64fe0566d4b30368.js` của bản PC.
- Với nhóm có mốc cũ và tin mới hơn, app tải ngược đến mốc cũ kể cả khi người dùng chưa mở nhóm. Mỗi lượt tải tối đa 20 trang mỗi nhóm và dành 90 giây cho cả đợt tải lịch sử. App lưu phần còn thiếu vào kho mã hóa để tiếp tục khi nhấn **F5** hoặc đăng nhập lại. Tin riêng vẫn đi qua hàng đợi và danh sách tin mới. Lịch sử cũ hơn có thể cần đồng bộ từ điện thoại.
- Nhấn **F5** để tải lại và xem bảng **Tin nhắn khi máy tắt**. Phần trăm ở đây tính theo số nhóm đã kiểm tra. Số tin nhận qua hàng đợi trong cả phiên được hiển thị riêng vì có thể trùng với tin tải từ lịch sử.
- Vào **Cài đặt → Đồng bộ và sao lưu** để chọn trực tiếp **Tự động**, **V1** hoặc **V2**. Bảng đồng bộ điện thoại hiện lượng dữ liệu đã nhận, số gói và số tin đã lưu. Khi chưa có dữ liệu, bảng hiện 0 B. Phần trăm xuất hiện khi có đủ thông tin để tính hoặc khi hoàn tất.

Kiểm thử bản mặc định trên Windows có **693 bài đạt, 0 lỗi, 6 bài bỏ qua**. Ba bài kiểm tra tải bù, nút V1/V2 và F5 đều đạt thêm ba lượt liên tiếp. Máy chủ giả lập trả về hai nhóm chưa mở và cố ý làm lỗi một trang để kiểm tra tải tiếp sau khi mở lại kho. Nhật ký nằm ở `dist/review-loop/restart-final.log` và `dist/review-loop/restart-repeat.log`. Đã đối chiếu mã bản dựng và SHA-256 của EXE với `dist/build.json`, kiểm tra gói phát hành và giữ bản sao EXE cũ. Chưa thử với điện thoại hoặc tài khoản thật.

## Kết quả theo từng lỗi

| Hiện tượng | Nguyên nhân tìm được | Thay đổi trong bản này |
| --- | --- | --- |
| Điện thoại yêu cầu đồng bộ sau đăng nhập nhưng PC im lặng | Core không chuyển tiếp thời điểm của từng sự kiện. App không dùng yêu cầu `transfer_after_login` để khởi động hoặc hiển thị đồng bộ. | Core giữ thời điểm sự kiện. App kiểm tra đúng máy, chọn yêu cầu mới nhất còn hạn 10 phút và truyền khóa tạm vào yêu cầu V1 hoặc V2. Khi không lưu lịch sử, app giải thích điều kiện còn thiếu. |
| Không thấy cách chọn V1 hoặc V2 | Nút đồng bộ đi thẳng vào chế độ tự chọn. | Vào **Cài đặt → Đồng bộ và sao lưu → Đồng bộ ngay** để chọn **Tự động**, **Đồng bộ V2** hoặc **Đồng bộ V1**. App kiểm tra quyền sử dụng từng giao thức theo cấu hình máy chủ. Có thể đổi phiên bản sau khi thất bại. |
| Khởi động lại mất dấu chưa đọc và mở nhóm không báo đã xem | Danh sách đã lưu thiếu số chưa đọc và mã tin mới nhất. Tin tải từ lịch sử không có yêu cầu báo đã xem như tin đến trực tiếp. Một số sự kiện xóa dấu chỉ áp dụng cho hội thoại con. | Lưu số chưa đọc trong kho mã hóa của từng tài khoản. Phân biệt tin mới nhận khi ngoại tuyến với lịch sử cũ. Đối chiếu dấu đã đọc ở tối đa 200 hội thoại gần đây. Chỉ gửi xác nhận cho tin khớp đang hiển thị trong cửa sổ có tiêu điểm, theo cài đặt riêng tư. Giữ yêu cầu để thử lại nếu gửi lỗi. |
| Camera tắt trên UI nhưng đầu nhận có thể vẫn thấy trạng thái bật | Core có thể chụp trạng thái cũ rồi gửi sau 250 ms, ghi đè thao tác trong app. Đây là một lỗi thứ tự gửi đã xác định. Chưa tái hiện hình ảnh trên thiết bị nhận thật. | App điều phối việc gửi trạng thái mic và camera ngay từ lúc kết nối. Giữ chặn gói camera tại đầu gửi, dừng nguồn hình và bỏ khung chờ. Xử lý thêm khi chủ phòng tắt camera, tạm giữ và dừng chia sẻ. |
| Chia sẻ màn hình mờ và thiếu lựa chọn âm thanh | Màn hình dùng cùng cấu hình nén với webcam. Giao diện chưa có lựa chọn thu âm thanh đầu ra. | Mã hóa riêng cho màn hình với H.264 tối đa 1920 × 1080, 24 khung/giây, tối đa 5,5 Mb/giây, giữ tỷ lệ và không phóng lớn nguồn nhỏ. Windows cho chọn chỉ hình hoặc kèm âm thanh hệ thống. |
| Chụp màn hình bị co vào khung chat, khó chọn màn hình phụ | Bản cũ lấy màn hình chính rồi co ảnh về kích thước cửa sổ ứng dụng. | Trên Windows, cửa sổ chọn vùng phủ toàn bộ desktop. Có thể bắt đầu kéo trên màn hình bên trái, bên trên hoặc màn hình chính. Thanh công cụ theo màn hình đang chọn. Esc hoặc chuột phải để hủy. |

## Các quyết định và giới hạn

- Khi bật **Tự đồng bộ khi đăng nhập**, app chỉ tự chạy nếu xác nhận được kho lịch sử trống trước khi tải dữ liệu. Nếu kho đã có tin, chưa xác định được mức độ đầy đủ hoặc tính năng tự động đang tắt, app hỏi **Đồng bộ ngay** hoặc **Để sau**. Cách này chưa tái tạo toàn bộ bước kiểm tra thiếu tin của bản PC gốc.
- Với dữ liệu cũ chưa lưu số chưa đọc, nếu máy chủ cho biết tin đến gần nhất mới hơn mốc đã xem thì app khôi phục ít nhất một tin chưa đọc. Chưa xác định được chính xác số tin ở các trang lịch sử chưa tải. Nhóm đã tắt thông báo giữ màu huy hiệu riêng.
- Chia sẻ toàn màn hình có thể hiển thị nhiều màn hình cùng lúc. Giới hạn 1080p áp dụng cho toàn bộ ảnh chia sẻ. Âm thanh hệ thống lấy từ thiết bị phát mặc định qua WASAPI, có thể gồm tiếng cuộc gọi và thông báo ngay cả khi đã tắt mic. Nếu không mở được nguồn này, app thông báo và chỉ chia sẻ hình. Tính năng gọi cần FFmpeg có trên máy.
- Chụp vùng trên Windows vẫn chịu giới hạn ảnh hiện tại, tối đa 8192 pixel mỗi chiều và 24 triệu pixel cho toàn desktop. Linux giữ cách chọn vùng cũ và chưa có thu âm thanh hệ thống.

## Đối chiếu mã nguồn

- `study/renderer/compact-app-pc.pretty.js` dòng 27834–27838 kiểm tra tên sự kiện, khóa tạm và thiết bị nhận. Trong `app/resources/upstream-ui/pc-dist/lazy/main-startup.e7df64fe0566d4b30368.js`, hai hàm `getLatestValidTransferAfterLoginEvent` và `checkAndTriggerAutoSync` xử lý thời hạn và điều kiện tự động.
- Cũng trong bản JS đã làm sạch, dòng 576302–576332 phân nhánh `clearUnreads` theo `type` và `sct`. Dòng 353947–353955 và 600663–600677 cho thấy lệnh 12006 gửi trạng thái mic/camera và lệnh 12064 gửi trạng thái chia sẻ.
- Các điểm sửa chính trong core gồm `client_events.go`, `event/message.go`, `event/system.go`, `call_media.go` và `call_media_callee.go`. Trong app, xem `login_transfer.go`, `phone_transfer.go`, `internal/inbox/replay.go`, `archive_directory.go`, `outbound_activity.go`, `calls.go`, `av.go`, `share_audio_windows.go` và `desktop_picker.go`.

## Kiểm tra trên bản thử trước đó `native-20261220T145356Z`

- Core qua `go test -count=1 ./...` và `go vet ./...`. App qua kiểm thử `./internal/...`, kiểm tra tĩnh và biên dịch cho Windows và Linux amd64.
- Bộ kiểm thử Windows với SDL có **690 bài đạt, 0 lỗi, 6 bài bỏ qua**. Năm bài cần môi trường hoặc tài khoản thật, một bài tạo ảnh thu nhỏ. Nhật ký cục bộ nằm tại `dist/review-loop/desktop-check3.log`.
- Chạy lặp năm lần 15 bài app và ba bài core liên quan đến đồng bộ, camera, âm thanh và chọn vùng. Tất cả đều đạt.
- Dùng máy chủ giả lập để kiểm tra yêu cầu V1/V2 và đường gửi `/api/group/seenv2`. Thử đóng và khôi phục kho tạm, phát lại tin trùng và kiểm tra cửa sổ mất tiêu điểm. Thử chặn video qua UDP nội bộ.
- FFmpeg mã hóa nguồn mẫu dài một giây. FFprobe giải mã được 24 khung 1920 × 1080. Khởi tạo được WASAPI trên Windows, chưa ghi âm hệ thống. Thử trộn PCM giả lập với mic bật và tắt.
- Đã tạo cửa sổ SDL ẩn có hai vùng màn hình mô phỏng, kiểm tra tọa độ âm, điểm ảnh gốc, chuyển màn hình và hủy. Đã chạy chính tệp EXE bằng `--version` và `preview`, xuất thành công giao diện sáng, tối và thu gọn.

## Những việc còn cần thiết bị thật để xác nhận

1. Sau khi đăng nhập, yêu cầu đồng bộ từ điện thoại. Kiểm tra điện thoại đóng gói, PC nhập đủ lịch sử và máy chủ nhận xác nhận hoàn tất cho từng giao thức được phép.
2. Thoát bằng Ctrl+Q khi một nhóm còn tin chưa đọc, nhận thêm tin khi PC đóng rồi mở lại. Kiểm tra dấu trên PC trước khi mở nhóm và dấu trên điện thoại sau khi đọc.
3. Trong cuộc gọi thử có sự đồng ý của bên nhận, tắt camera ngay lúc kết nối và khi đang gọi. Kiểm tra ở máy nhận, gồm lúc dừng chia sẻ. Thử chia sẻ âm thanh bằng nội dung không nhạy cảm để kiểm tra tiếng vọng và độ rõ.
4. Thử kéo vùng trên hai màn hình vật lý có mức thu phóng Windows khác nhau. Kiểm tra ảnh sao chép ở kích thước gốc.
