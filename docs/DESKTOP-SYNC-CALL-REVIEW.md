# Kiểm tra đồng bộ, cuộc gọi và chụp màn hình trên Windows

**Bản mặc định trên Windows** chạy qua `dist/ZaloGo.cmd` hoặc `dist/windows/ZaloGo.exe`. Xem mã bản dựng và SHA-256 trong `dist/build.json`. Tệp `dist/ZaloGo.exe` ở thư mục trên là bản cũ. Các thay đổi nằm ở cả `zalo-go` và core `zalo-api`. Chưa có bằng chứng cho thấy quá trình làm sạch JS gây ra những lỗi này.

## Chuyển nguồn hình khi gọi

Khi dừng chia sẻ, ứng dụng đọc lại trạng thái camera hiện tại. Nếu người dùng tắt camera trong lúc dừng bộ mã hóa, ứng dụng phải giữ camera tắt. Mỗi lần tắt hoặc thay nguồn hình làm mất hiệu lực các khung cũ còn chờ. Cả cuộc gọi riêng và nhóm đều kiểm tra nguồn trước khi gửi từng gói. Thử nghiệm [ở ứng dụng](../internal/desktop/call_camera_privacy_test.go) và [ở core](https://github.com/kami2k1/zalo-api/blob/main/client/call_video_source_test.go) dùng nguồn giả lập và UDP nội bộ. Chưa kiểm tra với thiết bị thật ở đầu bên kia.

## Tải bù khi mở lại và theo dõi đồng bộ

### Mốc tải, xác nhận và tin đã đọc

Ba loại dữ liệu được xử lý riêng. `get-last-msgs` lấy thông tin mới theo mã tin của mỗi hội thoại. Trang lịch sử dùng `globalMsgId`. Xác nhận đã xem phải dựa trên dữ liệu người đọc hoặc trên tin đã thật sự hiện trong cửa sổ đang nhận thao tác. Mã tạm do nhập từ điện thoại không được dùng làm giới hạn đã đọc.

- Mã trạng thái 4 trong lịch sử PC biểu thị trạng thái đọc trên thiết bị. Mã của giao thức điện thoại còn có bảng giá trị riêng. Bản nhập lại không tự biến tin gửi đi thành đã xem. Xem [kiểm thử trạng thái](../internal/desktop/read_status_sources_test.go) và [kiểm thử khởi động lại](../internal/desktop/receipt_restore_guard_test.go).
- Tin đã được người dùng nhìn thấy có thể cần gửi lại xác nhận khi mất mạng. Hàng đợi lưu theo tài khoản, xét thời hạn và mã lỗi, kiểm tra lại quyền trước mỗi lần gửi. Đóng cửa sổ và đăng xuất được xử lý riêng. Xem [điều kiện thử lại](../internal/desktop/seen_retry_guard_test.go).
- V2 lưu riêng phần đã ghi vào kho và phần máy chủ đã xác nhận. Sau sự cố, ứng dụng chỉ gửi lại phần còn thiếu nếu mốc lưu đủ tin cậy. Nếu cả hai lần ghi trạng thái sau xác nhận cùng thất bại, lần mở lại vẫn có thể thấy mốc cũ. Xem [kiểm thử gián đoạn](../internal/desktop/phone_transfer_restart_ack_test.go).

### Tin bị xóa và bản tạm trong My Documents

Một dòng lệnh `chat.delete` có thể mang cùng mã thiết bị với tin đích. Nó không phải bằng chứng gửi thành công. [Bộ lọc hiển thị](../internal/desktop/document_controls.go) đối chiếu từng phần tử lệnh với chính tài khoản, hội thoại, tác giả, mã tin và mã thiết bị. Không suy diễn từ nhãn chung của ảnh, tên tệp hay thời điểm gần nhau. Những hàng cũ bị lọc vẫn nằm trong kho.

Để kiểm tra sai khác khi cuộn, [bài thử SDL](../internal/desktop/document_scroll_test.go) yêu cầu mỗi bản chính phải xuất hiện theo cả hai chiều. Mỗi bản tạm được gộp phải khớp một bản chính đã vẽ. [Phép đối chiếu chỉ đọc](../internal/desktop/document_identity_probe_test.go) đọc cả dòng thô và phân biệt từng loại lệnh, không cần gửi tin, xóa hội thoại hoặc phát xác nhận đã xem.

### Lấy lại tin sau khi tắt ứng dụng

- Khi đăng nhập lại, core yêu cầu các sự kiện tiếp theo từ mốc đã lưu trên PC. Trước đây, nếu máy chủ thông báo một mốc mới hơn, core có thể nhảy qua các sự kiện trong thời gian PC tắt. Đối chiếu hàm `doGetOffline` trong `study/renderer/compact-app-pc.pretty.js` dòng 184019–184050.
- Khi hàng đợi bị tràn, app giữ mốc trước khi tràn và đọc danh sách nhóm trong trường `grids` của `/api/conv/cm/grOfl`. Có thể đối chiếu với `getGroupHasMessageOffline` và `getGroupsHaveMessageOffline` trong tệp `main-startup.e7df64fe0566d4b30368.js` của bản PC.
- **F5** gọi `get-last-msgs` và tải bù các nhóm có tin mới kể cả khi chưa mở. Với kho lịch sử trên máy, mỗi nhóm được tải tối đa 4 trang mỗi vòng rồi nhường lượt cho nhóm khác. Từng trang có 10 giây để phản hồi. Đợt tải lịch sử nhóm có 10 phút, sau đó app giữ mốc đã lưu để tiếp tục khi nhấn F5 hoặc đăng nhập lại. Nếu có tin mới trong khi còn trang dở, app tải phần mới rồi quay lại trang dở. Nhóm chưa có mốc cũ chỉ lấy trang đầu có dữ liệu. Tin riêng đi qua hàng đợi và danh sách tin mới.
- Bảng **Tin nhắn khi máy tắt** tính phần trăm theo số nhóm đã tải xong. Số tin từ hàng đợi là tổng của cả phiên, có thể trùng với lịch sử. Bấm F5 khi bảng đang tải sẽ xếp thêm một lượt kiểm tra. Dòng báo lỗi cho biết bước nào chưa hoàn tất.
- `get-last-seen` đối chiếu mốc đã đọc trên các thiết bị. Ứng dụng chỉ dùng `lastMsgId` của hội thoại đã hỏi, bỏ qua sự kiện hội thoại con. Khi khôi phục tab, ứng dụng chờ thao tác của người dùng và tin mới nhất xuất hiện trong cửa sổ có tiêu điểm trước khi ghi nhận đã đọc.
- Phiên đồng bộ điện thoại được ghi checkpoint không chứa khóa riêng. Nếu ứng dụng bị văng hoặc bị tắt giữa chừng, lần mở lại sẽ dọn phiên V1/V2 cũ trên máy chủ, báo rõ phiên bị gián đoạn và đưa nút thử lại. Nếu dữ liệu đã ghi xong nhưng ACK chưa gửi, ứng dụng giữ riêng trạng thái **Hoàn tất đồng bộ** để gửi lại ACK mà không tải trùng.

## Đối chiếu việc lưu dữ liệu và thử lại trên PC 26.12.20

### Ghép lịch sử điện thoại với giao diện PC

- V2 dùng mã toàn cục trong `oneone/…` và `group/…`. Để tìm người dùng, PC gửi mảng `noiseUids` cho `/api/gid/encrypt` và chuỗi JSON `globalUids` cho `/api/gid/decrypt`. Nhóm được ghép bằng `globalId` trong danh sách nhóm của tài khoản. Bản Go dùng khóa cục bộ `u<uid>` cho chat cá nhân và mã số cho nhóm. Không được bỏ ký tự đầu của một mã toàn cục chỉ vì nó bắt đầu bằng chữ u hoặc g.
- Kiểm tra đủ chỉ số gói trước khi ghi mốc chờ xác nhận cuối. Nếu điện thoại cung cấp phạm vi hội thoại, đối chiếu danh sách đã yêu cầu với phân vùng hoặc phạm vi đã nhận. Với phiên cũ thiếu trường phạm vi, không thể kết luận từng hội thoại rỗng chỉ từ số gói. Lượt bị gián đoạn vẫn giữ các trang đã ghi.
- Khi nâng cấp, chỉ ghép khóa cũ với đích đã xác minh trên đúng tài khoản. Mỗi trang được ghi trong một giao dịch. Nếu bị ngắt, lần mở sau tiếp tục từ các dòng còn lại. Bản đã xóa hoặc thu hồi được ưu tiên, bao gồm trường hợp thu hồi qua mã toàn cục. Không phát biên nhận đã đọc khi nạp lại lịch sử.
- My Documents dùng mã SendToMe riêng của tài khoản. Lịch sử PC dùng `/api/cm/getrecentv2`, `getoldv2` và `rgetv2` với `isOA=1`. Mốc trang cũ được lưu riêng với nhóm trùng mã số. Bản chỉ có mã tin tạm được ghép với bản trên máy chủ khi cùng hội thoại, người gửi, mã máy khách, loại, nội dung và thời gian gần nhau.
- Danh sách ghim hội thoại dùng `/api/pinconvers/list`. Dữ liệu ghim tin dùng `/api/friendboard/list` cho chat cá nhân và `/api/board/pin/list` cho nhóm. Kiểm thử thông thường dùng dữ liệu mẫu. Các kiểm tra tài khoản thật mặc định tắt và chỉ báo số liệu tổng.

### Nhóm V2 và đồng bộ chưa đầy đủ

Ở bản PC 26.12.20, trình xử lý hội thoại trong `shared-worker` tra mã nhóm trước khi yêu cầu tin. Các lần tra bổ sung chỉ xét mã còn thiếu, chờ lần lượt 0,5 giây, 1,5 giây và 3 giây. Hai lần liên tiếp không tìm thêm được mã nào thì dừng. Bản Go [đối chiếu danh sách nhóm](../internal/desktop/transfer_v2_groups.go) và cho phép làm mới danh sách cũ một lần nếu chưa có lần tải mới trong lượt đó. Lỗi tải danh sách ban đầu được báo riêng. Ứng dụng giữ nguyên phần mã sau `group/` và `oneone/`, kể cả khi mã bắt đầu bằng g hoặc u rồi đến chữ số.

Khi nhận xong nhưng chưa ghép được nhóm, ứng dụng báo **Đồng bộ chưa đầy đủ**. Trong chẩn đoán, `unmapped_groups` đếm nhóm bị bỏ qua trước khi yêu cầu tin và `unmapped_rows` đếm tin đã nhận nhưng chưa xác định được nhóm. Không thể suy ra số tin của nhóm chưa yêu cầu. Hai số này được ghi riêng trong kết quả của từng lượt mới, kể cả sau khi mở lại. Xác nhận cuối chỉ cho biết đã hoàn thành phiên truyền. Ứng dụng không tự gán lịch sử theo tên nhóm hoặc theo người gửi.

Xem [kiểm thử hai giai đoạn, danh sách cũ và màn hình kết quả](../internal/desktop/transfer_v2_groups_test.go) cùng [kiểm thử mã giống nhau và số tin đã thu hồi](../internal/desktop/transfer_v2_identity_regression_test.go). Các ca này dùng dữ liệu mô phỏng. Kết quả lưu từ phiên bản cũ không có các bộ đếm mới.

### Tiếp tục sau lỗi hoặc gián đoạn

- Khi một yêu cầu nhiều hội thoại hết thời gian chờ gói, bản PC lọc phần chưa nhận trong `takeUndeliveredScopes` và dùng `rePrepare` trong `shared-worker`. Cấu hình `sync_re_prepare_max_rounds` nằm trong `sync_2_pc`, mặc định 0, tối đa 3. Bản Go chỉ lùi mốc sau khi gói đã được kiểm tra và ghi thành công. Với một đoạn đã nhận liên tục, PC hạ mốc kết thúc xuống trước đoạn đó và trừ số dòng đã dùng khỏi giới hạn truy vấn nếu có. Nếu phiên thử lại nhiều hội thoại đã nhận thêm dữ liệu nhưng vẫn thiếu gói, ứng dụng có thể tách phần còn thiếu để yêu cầu từng hội thoại. Khi thiếu bằng chứng, bản Go có thể tải lại phần trùng. Khóa hội thoại và mã tin ngăn ghi lặp. Phiên bị gián đoạn được đóng bằng WS 591 với lý do lỗi, trước khi WS 590 yêu cầu phần còn thiếu với mã phiên mới.
- Khi điện thoại tạm nghỉ, `pauseBatchWait` và `resumeBatchWait` cho phép giữ thời gian chờ đã dùng. Mặc định `sync_keep_batch_wait_across_idle` bật. Thời gian chờ gói và thời gian đợi đánh thức được tính riêng. Trạng thái hoạt động lặp lại sau khi tiếp tục không tự kéo dài thời gian chờ gói.
- Mỗi gói được ghi cùng mốc tiến độ trong một giao dịch SQLite. Nếu hết hạn giữa chừng thì các gói đã ghi vẫn xem được. Chỉ hiển thị thành công sau khi hoàn tất nhập và nhận xác nhận. Giới hạn dọn bộ nhớ đệm trước đây có thể bật cả khi người dùng chưa chọn. Bản mới mặc định giữ lịch sử và không dọn tin đã nhập từ điện thoại khi giới hạn bộ nhớ đệm đang bật. Người dùng vẫn có thể xóa cuộc trò chuyện. Những tin đã bị dọn trước đó chỉ lấy lại được nếu nguồn còn dữ liệu.
- Theo `full_disk_check` mặc định của bản PC, ổ dưới 100 GiB báo đầy khi còn dưới 1%, ổ lớn hơn hoặc bằng 100 GiB khi còn dưới 1 GiB. Nếu đến ngưỡng này ứng dụng dừng trước khi ghi gói kế tiếp. Ngưỡng được đối chiếu ở các dòng 189813–189830, 190039–190040 và 794361–794370 của renderer đã định dạng.
- `TestV2RetryAfterHundredUnterminatedBatches` mô phỏng 100 gói thiếu cờ kết thúc bằng dữ liệu thử, kiểm tra mốc thời gian, gói gửi muộn, dữ liệu còn lại và xác nhận cuối. `TestPhoneLargeImportResidentSDL` chạy khi bật `TEST_GPU=1` và `ZALOGO_STRESS_PHONE=1`. Bài này dùng cửa sổ ẩn, kho tạm, 435.454 tin mẫu và 1.024 tin đến sau đó. Khi mở lại cần đủ 436.478 tin. Thời gian đo gồm đọc cài đặt, đọc một trang, cập nhật hộp thoại và vẽ bằng SDL. Không đo mạng hoặc thời gian đóng gói trên điện thoại.

Thay số tin mẫu bằng biến `ZALOGO_STRESS_PHONE_COUNT` trong khoảng 100.000 đến 2.000.000. Ví dụ, đặt `$env:ZALOGO_STRESS_PHONE_COUNT='1527008'` để thử nhập 1.527.008 tin và thêm 1.024 tin mới. Bài thử mở lại kho, kiểm tra số hàng còn hiển thị rồi đọc tin cuối của cả đợt đồng bộ lẫn các tin đến sau bằng hàm phân trang dùng cho khung chat.

### Kiểm tra lại đường nhập V2 ngày 01/01/2027

[Bài thử tải](../internal/desktop/transfer_responsiveness_test.go) đi qua bước tạo, đọc và kiểm tra bản tin V2, gồm cả tin chưa có mã máy chủ. Trên Windows với SDL phần mềm và `GOMAXPROCS=4`, mỗi lượt ghi 1.527.008 tin mẫu trong 60 nhóm và nhận thêm 1.024 tin. Sau khi mở lại, cả hai kho có đủ 1.528.032 hàng, gồm 1.531 tin dùng mã tạm.

| Cùng bộ dữ liệu | Toàn lượt | Số mẫu giao diện | 95% mẫu hoàn tất trong | Lần vẽ chậm nhất |
| --- | ---: | ---: | ---: | ---: |
| Trước khi tối ưu kiểm tra mã tạm | 242,23 giây | 3.027 | 11,96 ms | 75,96 ms |
| Sau khi tối ưu | 149,15 giây | 1.943 | 12,21 ms | 51,10 ms |

Thời gian nhập giảm khoảng 38% ở hai lượt này. Độ trễ của 95% mẫu giao diện vẫn quanh 12 ms. Mức tải nền có thể khác nhau. Đây là thời gian thử trên máy, không cho biết mức dùng CPU khi đồng bộ qua mạng. Các số liệu cũ bên dưới dùng phiên bản bài thử trước khi bổ sung bước đọc bản tin V2 và mã tạm.

### Đo khi ghi nhiều tin

Ba lượt độc lập ngày 28-12-2026 dùng `a695176`, Windows, `GOWORK=off`, `GOMAXPROCS=4`, SDL phần mềm 1.100 × 800 và kho tạm mới mỗi lượt. Cả ba lần mở lại đều có đủ 436.478 tin. Thời gian giao diện chỉ tính một lần đọc cài đặt, lấy một trang lịch sử, cập nhật hộp thoại và vẽ, không bao gồm thời gian chờ sự kiện. Mẫu bộ nhớ riêng và bộ nhớ thường trú được lấy mỗi 250 ms. Chúng là giá trị cao nhất quan sát được trong tiến trình thử.

| Lượt | Thời gian ghi và xử lý | Mẫu giao diện | Phân vị 95 | Chậm nhất | Bộ nhớ riêng | Bộ nhớ thường trú |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 27,39 giây | 394 | 10,3 ms | 20,7 ms | 78,4 MiB | 52,9 MiB |
| 2 | 13,89 giây | 218 | 12,1 ms | 25,3 ms | 75,0 MiB | 49,9 MiB |
| 3 | 13,23 giây | 207 | 10,6 ms | 14,2 ms | 76,1 MiB | 51,0 MiB |

Lượt thử lớn hơn trên Windows ngày 30-12-2026 chạy đồng thời với bộ kiểm thử ứng dụng. Máy có 8 bộ xử lý logic, `GOMAXPROCS=4`, SDL phần mềm 1.100 × 800. Sau khi nhập 1.527.008 tin và ghi thêm 1.024 tin, kho mở lại có 1.528.032 hàng. Hai lần đọc qua giao diện phân trang đều tìm được tin cuối như dự kiến.

| Ghi và xử lý | Mẫu giao diện | Phân vị 95 | Chậm nhất | Bộ nhớ riêng cao nhất | Thường trú cao nhất | CPU trung bình toàn máy của tiến trình thử |
| --- | --- | --- | --- | --- | --- | --- |
| 162,55 giây | 2.043 | 13,55 ms | 46,64 ms | 85,7 MiB | 61,2 MiB | 5,61% |
| 104,85 giây | 1.411 | 8,90 ms | 43,40 ms | 87,73 MiB | 62,27 MiB | 7,08% |

Lượt đầu dùng 73,56 giây CPU trong 163,80 giây chạy tiến trình và có 624 mẫu quan sát bộ nhớ. Khi chạy lại riêng cùng khối lượng dữ liệu, tiến trình dùng 60 giây CPU trong 105,90 giây và có 207 mẫu bộ nhớ. Tỉ lệ CPU đã chia cho 8 bộ xử lý logic. Cả hai lượt dùng kho tạm và tin văn bản tạo sẵn, không tải ảnh hoặc truyền gói từ điện thoại.

Trong lần chạy chung với bộ kiểm thử toàn ứng dụng, có một mẫu giao diện mất 210 ms. Các phép đo này dùng dữ liệu tổng hợp và không thể khẳng định độ trễ khi đang dùng tài khoản thật, tải tệp, giải mã gói hay xử lý nhiều sự kiện mạng cùng lúc.

### Nội dung trích dẫn tự xóa

Tin trả lời có thể còn tồn tại sau khi tin được trích dẫn hết hạn. Khi nhập mới, [V1](../internal/desktop/transfer_v1_quote_expiry_test.go) và [V2](../internal/desktop/sync_v2_quote_expiry_test.go) giữ tin trả lời nhưng bỏ nội dung trích dẫn có thời hạn riêng. Kho hiện tại chưa có lịch xóa riêng từng trích dẫn như bản PC. Trong khoảng trước khi hết hạn, bản Go vì thế có thể hiển thị ít thông tin hơn. Thay đổi áp dụng cho các lượt nhập mới, không sửa lại lịch sử đã lưu trước đó.

## Đọc trạng thái đồng bộ điện thoại

Mở **Cài đặt → Đồng bộ và sao lưu** để chọn **Tự động**, **V1** hoặc **V2**. Máy chủ có thể thay đổi thời hạn theo cấu hình tài khoản. Với V2, **mã 5** cho biết được bỏ qua bước xác nhận. **0 byte** nghĩa là PC chưa nhận được nội dung tệp. Chỉ từ hai thông tin đó chưa thể kết luận điện thoại đang đóng gói hay đã ngừng. Giao thức không báo phần trăm của bước này.

Mục **Lần đồng bộ gần nhất** hoặc **Lần trước** lưu riêng kết quả V1 và V2 trên PC, gồm tín hiệu cuối, mã trạng thái, thời gian chờ khi hết hạn, số gói và số byte. Bản cũ chỉ có một bản ghi nên có thể không khôi phục được lượt trước đó. Khi bị văng, PC kiểm tra bản ghi, gửi lại xác nhận nếu đã nhập tin xong hoặc thử dọn phiên bị gián đoạn. Nếu dọn phiên thất bại, PC giữ trạng thái đó để thử lại. Với V2, khi bản ghi phiên dở đã từ 24 giờ, PC bỏ lệnh đóng cũ và cho phép yêu cầu mới. Không áp dụng giới hạn này cho lượt đã ghi tin thành công còn thiếu xác nhận hoàn tất. Trong luồng V2 đã đối chiếu, PC nhận sự kiện qua WebSocket. Chưa thấy một lệnh đọc trạng thái trực tiếp của điện thoại sau khi mất phiên.

| Bước | V1 | V2 |
| --- | --- | --- |
| Yêu cầu | `pull_mobile_msg`, mặc định chờ xác nhận 180 giây kể từ khi gửi | WS 590, mặc định chờ xác nhận 600 giây theo nguồn thủ công hoặc tự động |
| Điện thoại phản hồi | `syncmsgmb/user_confirm` có mã 1 hoặc 3 là đồng ý, 2 là bận, 0 là từ chối | `transfer_sync2/transfer_status` có mã 1 hoạt động, 2 tạm dừng, 3 chờ xác nhận, 4 xác nhận, 5 bỏ qua xác nhận, 6 từ chối, 7 hủy, 8 bận, 9 thiếu dung lượng, 10 đăng xuất |
| Chuẩn bị gói | Sau khi đồng ý, bắt đầu thời hạn riêng mặc định 600 giây. Khi có vé, PC gọi `get_crossdb` và vẫn nhận `syncmsgmb/syncmsg_info` nếu truy vấn bị lỗi tạm thời hoặc chưa có gói | Sau mã 4 hoặc 5, PC chờ `transfer_sync2/upload_batch` theo `batch_timeout`. Giá trị dự phòng là 10 giây. Cấu hình 30 giây cũng đã được quan sát. Nếu điện thoại báo tạm dừng, PC dùng WS 592 và chờ tối đa 180 giây cho lần đánh thức. Mã 1 từ đúng điện thoại và phiên đang chạy có thể gia hạn thời gian chờ gói trong giới hạn của lượt đó. Lặp mã 4 hoặc 5 không kéo dài lượt chờ |
| Tải và lưu | Hiển thị số byte, số gói và số tin đã lưu. Khi biết tổng kích thước, hiển thị phần trăm của gói hiện tại | Hiển thị theo từng gói vì tổng số gói ở các phần tiếp theo có thể chưa xác định |

**Sao chép chẩn đoán** lấy tối đa 24 sự kiện gần nhất trong bộ nhớ, kèm thời điểm, lệnh, mã số, giới hạn chờ nếu có và bộ đếm. Báo cáo bỏ qua nội dung tin, tên thiết bị, ID tài khoản, mã phiên, khóa, URL và nội dung lỗi thô. Nút này chỉ chép vào clipboard. Ứng dụng không tự gửi báo cáo.

V1 đọc JSON, SQLite và, trên Windows x64, container `$zdb/ZDB4` khi đã cài sẵn bộ đọc tương thích của Zalo PC 26.12.20 hoặc 26.12.10 và Node.js 24.21.0 x64. Hai thành phần này không được đóng gói theo ứng dụng. Chương trình kiểm tra chữ ký và SHA-256 theo [danh sách phiên bản](../internal/desktop/transfer_v1_host_windows.go), chạy bộ đọc trong tiến trình phụ và dọn dữ liệu tạm trước khi xác nhận hoàn tất. Thiếu thành phần tương thích thì ứng dụng báo ở bước mở gói. Có thể chọn V2 nếu tài khoản cho phép.

Đường nhập V1 dùng lệnh 12390 để chuyển hai danh sách mã tài khoản và mã nhóm, kiểm tra độ dài kết quả và đối chiếu thành viên nhóm. Xem [mã ánh xạ](../internal/desktop/transfer_v1_identity.go) và [test nhập dữ liệu](../internal/desktop/transfer_v1_import_test.go). Đã chạy test dữ liệu mẫu và kiểm tra bộ đọc cài sẵn với tệp thử. Vẫn cần một lượt V1 mới từ điện thoại để xác nhận toàn bộ quá trình với gói thật.

Khi chẩn đoán, hãy phân biệt ba trường hợp.

- WS 590 được máy chủ nhận và điện thoại báo 5 nhưng chưa có `upload_batch`. PC chưa có địa chỉ để tải tệp.
- Đã có thông tin gói nhưng bước `download_chunk` trả HTTP 404. Máy chủ không tìm thấy tệp. V1 thử lại tối đa hai lần, mỗi lần cách 5 giây. Hết lượt cần yêu cầu gói mới. Lỗi này chưa đủ để xác định tệp bị thiếu vì nguyên nhân nào.
- Đã nhận tệp và ghi lịch sử nhưng xác nhận cuối thất bại. Chọn **Hoàn tất đồng bộ** để gửi lại xác nhận, không nhập trùng tin.

Khi chạy thử có chủ đích, có thể đặt `ZALOGO_SYNC_TRACE=1` cho riêng tiến trình trước khi mở app. Nhật ký nằm trong `%LOCALAPPDATA%\ZaloGo\sync-check-<PID>.log`, ghi tối đa 4.096 dòng trong 30 phút và giảm tần suất ghi các bước lặp lại. Nó chỉ nhận các tên lệnh đã định, mã số, giai đoạn và bộ đếm. Không ghi nội dung hội thoại, cookie, đường dẫn tải hoặc mã phiên. Mặc định ứng dụng tắt chế độ này.

## Kiểm tra cuộn lịch sử My Documents

Với `TEST_GPU=1`, bài `TestDocumentWheelAcrossArchiveWindowsSDL` tạo một kho tạm gồm 195 tin có chiều cao khác nhau và nhiều tin trùng thời điểm. Bài thử cuộn từng nấc từ tin mới nhất đến tin cũ nhất rồi trở về đầu, kiểm tra từng mã tin đã xuất hiện trên màn hình theo cả hai chiều và phát hiện khung nhìn trống.

Để đối chiếu hồ sơ của chính bạn, chỉ chạy `TestLiveMyDocumentsReadOnly` khi bạn muốn dùng phiên đã đăng nhập. Bật `LIVE_ACCOUNT_READ_PROBE=1`, `LIVE_MY_DOCUMENTS_READ_PROBE=1` và `LIVE_DOCS_DEEP_COMPARE=1` để so sánh kho chỉ đọc với lịch sử máy chủ, tối đa 60 trang cũ. Thêm `TEST_GPU=1` và `LIVE_DOCS_WHEEL=1` để thử cuộn trong cửa sổ ẩn. Phần cuộn đọc dữ liệu cục bộ, không gửi xác nhận đã xem. Kết quả chỉ in số liệu tổng hợp. Nếu còn `more=true`, lần đối chiếu chưa đi đến trang cuối.

## Kiểm tra hiệu năng F5 trên Windows

### Lượt thử ngày 31/12/2026

Dùng máy chủ giả, kho tạm trên Windows và core công khai 5308b66. Mỗi dòng bên dưới tóm tắt ba lượt chạy trước và ba lượt sau khi gom cập nhật của bước nạp tin cuối. Mỗi lượt vẫn kiểm tra tin còn đủ trong kho và số chưa đọc.

| Kịch bản | Trước | Sau |
| --- | --- | --- |
| 300 nhóm, 900 tin, số lần kho tin nhắn đánh thức giao diện | 305–307 | 7 |
| 25 nhóm, 12.500 tin, có SDL, số lần kho đánh thức giao diện | 35–36 | 10–14 |
| 25 nhóm, 12.500 tin, có SDL, thời gian trung vị | 0,962 giây | 0,849 giây |

Số lần đánh thức khác với tỷ lệ sử dụng CPU. [Kiểm tra riêng](../internal/desktop/preview_batch_test.go) bảo đảm giữ các mốc giao nhận khi khởi động và không trì hoãn tin trực tiếp.

[Thử nhập lớn](../internal/desktop/transfer_responsiveness_test.go) ghi 1.527.008 tin giả lập cùng 1.024 tin mới, mở lại SQLite và kiểm tra số dòng cùng tin cuối của hai luồng. Hai lượt mất 183 và 190 giây. Lượt hai có 2.370 mẫu, 95% lần cập nhật và vẽ trạng thái hoàn thành trong 10,7 ms. Lần vẽ chậm nhất mất 54,5 ms. Đọc thử trang lịch sử riêng có lần mất 102,6 ms. Lượt đầu chưa tách các bước, độ trễ tổng cộng cao nhất là 351,3 ms. Đây là thử tải trên máy, không đo thời gian đóng gói và truyền từ điện thoại.

### Lượt thử ngày 27/12/2026

Kết quả ngày 27-12-2026 dùng `GOWORK=off`, core công khai `1229536` và Core i3-10105F. Mỗi lượt chạy trên một kho SQLite mới với 25 nhóm × 10 trang × 50 tin. Máy chủ giả lập trả thêm 25 bản xem trước trùng với lịch sử. Bài đo kiểm tra số tin duy nhất trên đĩa và số chưa đọc.

| Chỉ số | Lượt 1 | Lượt 2 | Lượt 3 |
| --- | ---: | ---: | ---: |
| Ghi kho, không vẽ | 0,822 giây | 0,842 giây | 0,815 giây |
| Có SDL phần mềm 1100 × 800 | 2,545 giây | 2,383 giây | 0,831 giây |
| Số lần vẽ lại khi có SDL | 23 | 21 | 18 |
| Số lần hộp thư yêu cầu cập nhật UI khi có SDL | 37 | 36 | 34 |
| Tổng cấp phát trong lượt có SDL | 116,1 MB | 116,1 MB | 115,9 MB |
| Tin duy nhất và chưa đọc | 12.500 | 12.500 | 12.500 |

Phép đo trước đây trên `2002f7d` với cùng kịch bản ghi nhận 157–162 lần vẽ, tổng cấp phát trung vị 872 MB và đếm thừa 16 tin chưa đọc. Thời gian chạy SDL hiện còn dao động, có lượt chậm hơn trung vị 1,423 giây của bản đó. Tổng cấp phát khác với lượng RAM đang dùng. Cần đo riêng CPU với tài khoản thật khi tải bù.

Để chạy lại trên Windows, đặt SDL2.dll cạnh tệp kiểm thử như trong `build.ps1` rồi chạy trong thư mục dự án.

```powershell
$env:CGO_ENABLED = '0'
$env:TEST_GPU = '1'
$env:SDL_AUDIODRIVER = 'dummy'
go test -c -o dist/reload-check.exe ./internal/desktop
& .\dist\reload-check.exe '-test.run=^$' '-test.bench=^BenchmarkOfflineReload(Archive|SDL)$' '-test.benchtime=1x' '-test.count=3' '-test.benchmem'
```

### Đo lại khi đã có dữ liệu trong bộ nhớ

Bài `BenchmarkOfflineReloadResidentSDL` giữ thêm 32 MiB dữ liệu sống trong bộ nhớ Go suốt lượt tải. Mục đích là đo ảnh hưởng của giới hạn bộ nhớ thấp trên hồ sơ lớn. Đây là dữ liệu giả lập. Thử hai cấu hình trên cùng tệp kiểm thử Windows, với bốn luồng Go, SDL phần mềm và kho lịch sử tạm. Chạy xen kẽ, ba tiến trình riêng cho mỗi cấu hình, mỗi tiến trình chạy một lượt. Bảng dùng trung vị.

| Chỉ số | Giới hạn cũ 32 MiB, GOGC 100 | Mặc định mới GOGC 60, không ép giới hạn 32 MiB |
| --- | ---: | ---: |
| Phần tải lịch sử | 9,77 giây | 1,02 giây |
| Thời gian CPU của tiến trình, lấy mẫu | 11,06 giây | 1,61 giây |
| Số chu kỳ thu gom rác của tiến trình | 1.528 | 9 |
| Bộ nhớ thường trú cao nhất quan sát được | 87,9 MiB | 110,5 MiB |
| Lần vẽ | 136 | 22 |
| Tin đã thêm và chưa đọc | 12.500 | 12.500 |

Mẫu bộ nhớ thường trú và CPU lấy mỗi 75 ms, số lần thu gom tính từ `GODEBUG=gctrace=1`. Đây là thời gian CPU tích lũy, khác với phần trăm CPU trong Task Manager. Bài thử không khẳng định mọi tài khoản đều có mức cải thiện đó. Ứng dụng vẫn tôn trọng cấu hình `GOGC` và `GOMEMLIMIT` người vận hành đặt bên ngoài.

## Kết quả theo từng lỗi

| Hiện tượng | Nguyên nhân tìm được | Thay đổi trong bản này |
| --- | --- | --- |
| Điện thoại yêu cầu đồng bộ sau đăng nhập nhưng PC im lặng | Core không chuyển tiếp thời điểm của từng sự kiện. App không dùng yêu cầu `transfer_after_login` để khởi động hoặc hiển thị đồng bộ. | Core giữ thời điểm sự kiện. App kiểm tra đúng máy, chọn yêu cầu mới nhất còn hạn 10 phút và truyền khóa tạm vào yêu cầu V1 hoặc V2. Khi không lưu lịch sử, app giải thích điều kiện còn thiếu. |
| Không thấy cách chọn V1 hoặc V2 | Nút đồng bộ đi thẳng vào chế độ tự chọn. | Vào **Cài đặt → Đồng bộ và sao lưu → Đồng bộ tin nhắn** để chọn **Tự động**, **Đồng bộ V2** hoặc **Đồng bộ V1**. App kiểm tra quyền sử dụng từng giao thức theo cấu hình máy chủ. Có thể đổi phiên bản sau khi thất bại. |
| Khởi động lại mất dấu chưa đọc và mở nhóm không báo đã xem | Mốc đã nhận có thể mới hơn mốc đã xem. Một số sự kiện xóa dấu chỉ áp dụng cho hội thoại con. | Lưu số chưa đọc theo từng tài khoản. Đối chiếu các hội thoại chưa đọc trước, sau đó kiểm tra thêm tối đa 200 hội thoại gần đây. Chỉ gửi xác nhận khi tin khớp đã hiển thị và cài đặt riêng tư cho phép. |
| Tin gửi sau bị báo đã xem | Thời điểm nhận biên nhận có thể muộn hơn thời điểm gửi tin tiếp theo. Thành viên nhóm có thể đọc đến các tin khác nhau. | Ưu tiên mã tin gốc, chỉ dùng thời gian khi thiếu mã tin. Lưu mốc riêng từng thành viên và loại biên nhận từ chính tài khoản. |
| Bấm nhanh làm tách cửa sổ chat | Nhấp đúp vào dòng hội thoại từng kích hoạt cửa sổ riêng. | Nhấp đúp vẫn chọn hội thoại. Dùng **Mở cửa sổ riêng** hoặc **Ctrl+Shift+O** để tách. Cửa sổ chính hiện hai nút chuyển cửa sổ và không xác nhận đã xem khi tin nhắn nằm ở cửa sổ riêng. |
| Camera tắt trên UI nhưng đầu nhận có thể vẫn thấy trạng thái bật | Core có thể chụp trạng thái cũ rồi gửi sau 250 ms, ghi đè thao tác trong app. Đây là một lỗi thứ tự gửi đã xác định. Chưa tái hiện hình ảnh trên thiết bị nhận thật. | App điều phối việc gửi trạng thái mic và camera ngay từ lúc kết nối. Giữ chặn gói camera tại đầu gửi, dừng nguồn hình và bỏ khung chờ. Xử lý thêm khi chủ phòng tắt camera, tạm giữ và dừng chia sẻ. |
| Chia sẻ màn hình mờ và thiếu lựa chọn âm thanh | Màn hình dùng cùng cấu hình nén với webcam. Giao diện chưa có lựa chọn thu âm thanh đầu ra. | Mã hóa riêng cho màn hình với H.264 tối đa 1920 × 1080, 24 khung/giây, tối đa 8 Mb/giây, giữ tỷ lệ và không phóng lớn nguồn nhỏ. Windows cho chọn chỉ hình hoặc kèm âm thanh hệ thống. |
| Chụp màn hình bị co vào khung chat, khó chọn màn hình phụ | Bản cũ lấy màn hình chính rồi co ảnh về kích thước cửa sổ ứng dụng. | Trên Windows, cửa sổ chọn vùng phủ toàn bộ desktop. Có thể bắt đầu kéo trên màn hình bên trái, bên trên hoặc màn hình chính. Thanh công cụ theo màn hình đang chọn. Esc hoặc chuột phải để hủy. |

## Các quyết định và giới hạn

- Khi bật **Tự đồng bộ khi đăng nhập**, app chỉ tự chạy nếu xác nhận được kho lịch sử trống trước khi tải dữ liệu. Nếu kho đã có tin, chưa xác định được mức độ đầy đủ hoặc tính năng tự động đang tắt, app hỏi **Đồng bộ ngay** hoặc **Để sau**. Cách này chưa tái tạo toàn bộ bước kiểm tra thiếu tin của bản PC gốc.
- Với dữ liệu cũ chưa lưu số chưa đọc, nếu máy chủ cho biết tin đến gần nhất mới hơn mốc đã xem thì app khôi phục ít nhất một tin chưa đọc. Chưa xác định được chính xác số tin ở các trang lịch sử chưa tải. Nhóm đã tắt thông báo giữ màu huy hiệu riêng.
- Chia sẻ toàn màn hình có thể hiển thị nhiều màn hình cùng lúc. Giới hạn 1080p áp dụng cho toàn bộ ảnh chia sẻ. Âm thanh hệ thống lấy từ thiết bị phát mặc định qua WASAPI, có thể gồm tiếng cuộc gọi và thông báo ngay cả khi đã tắt mic. Nếu không mở được nguồn này, app thông báo và chỉ chia sẻ hình. Tính năng gọi cần FFmpeg có trên máy.
- Chụp vùng trên Windows vẫn chịu giới hạn ảnh hiện tại, tối đa 8192 pixel mỗi chiều và 24 triệu pixel cho toàn desktop. Linux giữ cách chọn vùng cũ và chưa có thu âm thanh hệ thống.

## Đối chiếu mã nguồn

Bản 26.12.20 dùng `compact-app-pc.pretty.js` dòng 28031 và 373136 cho V1. `main-startup` tại 726904–727600, 733113–733865 và 762061–763200 cho thấy các mốc chờ và tải gói. V2 dùng `shared-worker` tại 284535–287040, 289183–290890 và 295022–297750. Xem thêm [bảng trạng thái theo phiên bản](API-STATE-AUDIT.md). Các vị trí bên dưới thuộc bản tham chiếu 26.10.20.

- Trong `compact-app-pc.pretty.js`, xem dòng 27840–27877 cho mã xác nhận V1, 341740–341746 cho hai thời hạn mặc định và 601794–601829 cho các lệnh V1. Bản `main-startup` dùng `getRequestBackupTimeout` để tính lại thời hạn khi vào `wait_for_backup`.
- Xem thêm dòng 167711–167782 cho trạng thái chờ và tạm dừng V2, 385906–385926 cho mốc đã xem theo thành viên và 662296–662339 cho từng lô `get-last-seen`.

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
