# Kiểm thử Zalo Go trên Windows và Linux

Ngày 17/12/2026 · x86-64 · Go 1.27.1 · SDL2 · [Hướng dẫn chạy](../README.md)

## Kết quả chính

Với 2.000 nhóm trong cửa sổ 1000 × 720 và mức phát đặt trước là 2.000 tin văn bản mỗi giây, cả hai bản nhận và lưu đủ 20.000 bản ghi mã hóa. Windows đạt 2.002 và 2.001 tin/giây, working set đỉnh **41,05 MB và 41,75 MB**. Máy ảo Linux đạt **2.000 tin/giây**, với maxrss **49,61 MB**.

**Chưa thể cam kết luôn dưới 50 MB.** Direct3D 11 trên Windows đạt 58,96 MB. Private commit của Windows khi bật lưu là 70,07 và 69,85 MB. Các lượt chỉ đo tiến trình nhận tin mô phỏng. Chưa tính mạng thật, ảnh đại diện, tệp đính kèm hay các tiến trình FFmpeg và FFplay khi gọi. Chưa so sánh trực tiếp với Zalo PC trên cùng tài khoản.

## Cách đo

- Sự kiện đi qua bộ điều phối của zalo-api, bộ đệm hội thoại, cửa sổ SDL và tùy chọn ghi SQLite mã hóa. Bộ đệm RAM giữ khoảng 2 MiB tin gần nhất. Các kịch bản bật lưu kiểm tra số hàng trong SQLite sau khi ghi xong. Mọi lượt đều có `duplicates=0` và `rejected=0`.
- Một MB bằng 1.000.000 byte. Windows báo working set cao nhất. RAM riêng và private commit lấy tại `before_flush` nếu bật lưu hoặc `complete` nếu chỉ dùng RAM. Private commit là bộ nhớ riêng hệ điều hành cam kết cấp cho tiến trình. Không ép thu hồi working set để đo.
- CPU tính bằng thời gian CPU của tiến trình chia cho thời gian thực. 100% tương ứng một lõi. Tốc độ nhận tính đến khi bộ điều phối xử lý xong. Tổng thời gian bao gồm chờ ghi hết dữ liệu. Lượt không ghi tốc độ đặt trước phát nhanh nhất có thể.
- Trên Windows, `dist/measure.exe` dùng cùng mã nguồn và tùy chọn tối ưu như ZaloGo.exe, có cửa sổ đo ẩn và in số liệu ra console. Ảnh tạo từ giao diện mẫu và các bài thử SDL. Các lượt đo Windows chạy sau khi máy ảo đã tắt.
- Linux chạy tệp thực thi có cùng SHA-256 với tệp trong gói phát hành, trên máy ảo QEMU TCG hai CPU ảo, X11/Xvfb, SDL software và không có mạng. Chưa thử GPU Linux hoặc máy Linux vật lý.

## Windows

Cửa sổ mặc định 1000 × 720, vẽ bằng CPU trừ khi ghi rõ. [Nhật ký](load-windows.txt) · [Lượt đo lại](load-windows-repeat.txt)

| Tải trên 2.000 nhóm | Tin/giây thực tế | RAM đỉnh (MB) | RAM riêng (MB) | Private commit (MB) | CPU một lõi |
| --- | ---: | ---: | ---: | ---: | ---: |
| 100.000 tin, 1352 × 824 | 769.059 | 37,01 | 20,23 | 68,36 | 162,37% |
| 1.000.000 tin, 1352 × 824 | 745.375 | 39,78 | 21,62 | 69,83 | 217,60% |
| 100.000 tin, Direct3D 11, 1352 × 824 | 680.980 | 58,96 | 31,56 | 94,99 | 145,71% |
| 20.000 tin, đặt 2.000/giây | 2.002 | 35,67 | 19,04 | 67,47 | 7,45% |
| 20.000 tin, đặt 2.000/giây, bật lưu | 2.002 | 41,05 | 21,73 | 70,07 | 13,60% |
| 100.000 tin, 90% vào một nhóm, đặt 10.000/giây, bật lưu | 7.185 | 42,88 | 22,88 | 71,09 | 41,91% |
| 100.000 tin, bật lưu | 6.313 | 42,59 | 22,30 | 70,91 | 55,44% |
| 20.000 tin, đặt 2.000/giây, bật lưu, đo lại | 2.001 | 41,75 | 21,82 | 69,85 | 15,23% |
| 100.000 tin, 90% vào một nhóm, đặt 10.000/giây, bật lưu, đo lại | 7.675 | 42,78 | 22,35 | 70,71 | 44,29% |

Ở lượt bật lưu 20.000 tin, ứng dụng nhận xong sau 9,990 giây và ghi xong sau 10,109 giây. Khi dồn 90% trong 100.000 tin vào một nhóm, hai lượt đạt 7.185 và 7.675 tin/giây so với mục tiêu 10.000 tin/giây.

## Linux

RSS và PSS đọc từ `/proc/self/smaps_rollup`. PSS phân bổ bộ nhớ dùng chung theo số tiến trình sử dụng. Cột maxrss lấy từ `getrusage`, có thể chênh nhẹ với RSS vì hai bộ đếm được cập nhật riêng. CPU và tốc độ tính cho cả lượt. [Nhật ký và kiểm thử Linux](load-linux.txt)

| Tải trên 2.000 nhóm | Thời điểm | Tin/giây | RSS (MB) | PSS (MB) | RAM riêng (MB) | maxrss (MB) | CPU một lõi |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 100.000 tin, 1352 × 824 | Kết thúc | 32.178 | 47,39 | 43,69 | 39,99 | 47,28 | 162,39% |
| 100.000 tin, 90% vào một nhóm, 1352 × 824 | Kết thúc | 39.019 | 45,02 | 41,36 | 37,70 | 45,05 | 161,01% |
| 20.000 tin, đặt 2.000/giây, 1352 × 824 | Kết thúc | 2.002 | 45,16 | 41,49 | 37,82 | 44,93 | 75,91% |
| 20.000 tin, đặt 2.000/giây | Kết thúc | 2.001 | 45,60 | 42,71 | 39,81 | 45,42 | 68,67% |
| 6.000 tin, đặt 500/giây, bật lưu | Trước khi ghi xong | 500 | 46,80 | 43,94 | 41,08 | 46,74 | 77,20% |
| Cùng lượt trên | Kết thúc | 500 | 45,71 | 42,85 | 39,99 | 46,74 | 77,20% |
| 20.000 tin, đặt 2.000/giây, bật lưu | Trước khi ghi xong | 2.000 | 49,73 | 46,83 | 43,93 | 49,61 | 138,77% |
| Cùng lượt trên | Kết thúc | 2.000 | 48,59 | 45,69 | 42,80 | 49,61 | 138,77% |

Với 20.000 tin và bật lưu, máy ảo nhận xong sau 10,000 giây và ghi xong sau 10,362 giây. Không dùng tốc độ máy ảo để dự báo hiệu năng máy thật.

## Kiểm tra chức năng

- Ứng dụng và thư viện qua `go test ./...`, `go vet ./...` và `go mod verify`. Ứng dụng qua `GOOS=linux go vet ./...`. Gói ứng dụng chính có 57 bài đạt trên Windows và 54 trên Linux. Windows chạy thêm 171 lượt kiểm thử đạt trong ba lần xáo trộn. Tiện ích tạo ảnh thu nhỏ được bỏ qua trên cả hai máy. Linux thiếu FFmpeg và FFplay nên bỏ qua ba bài đa phương tiện. Chưa chạy `-race` cho bản này. [Nhật ký Windows](ui-test-windows.txt) · [Ba lượt xáo trộn](ui-test-windows-repeat.txt)
- Bài thử nhập liệu gồm ký tự tiếng Việt tách dấu, emoji ghép, chọn chữ, con trỏ, xuống dòng, hoàn tác, clipboard giả, định dạng, tên người được nhắc và mức ưu tiên. Kiểm tra chuyển hội thoại, mở lại SQLite và khôi phục khi gửi lỗi trong lúc soạn tiếp.
- Bài thử tìm kiếm gồm chuyển trang trong 1.027 tin có trùng thời điểm, tìm hai chiều trên 600 tin mã hóa, tìm không dấu trong nhiều hội thoại, quay lại đoạn chat và kiểm tra tin đã thu hồi. Mỗi trang kết quả toàn cục giữ tối đa 50 đoạn trích. Khung cuộn lịch sử giữ tối đa 128 tin.
- Kiểm tra tiếp tục đồng bộ sau khi đóng, phân tách giữa tài khoản và nhóm, hủy tác vụ, từ chối con trỏ lặp, hoàn tác cả giao dịch nếu không lưu được vị trí tải tiếp. Mô phỏng sự kiện sau biên nhận, tin tự xóa và tin mã hóa đầu cuối. Kiểm tra menu chuột phải, chọn tin ghim thứ 49, chuyển tiếp giữa 2.000 hội thoại, hạn tắt thông báo và phản hồi cũ.
- Bài thử dữ liệu mẫu và HTTP giả kiểm tra danh bạ, nhóm, thêm thành viên, hồ sơ, phân quyền, danh thiếp, nhắc tên, nhãn, sticker, bình chọn, ghi chú, trạng thái đang nhập, đã xem, lưu tệp và giới hạn chuyển hướng. Chưa xác nhận máy chủ thật chấp nhận mọi yêu cầu.
- Windows tạo âm thanh và video tổng hợp, kiểm tra giải mã Opus, H.264, AAC và phát bằng FFplay với thiết bị giả. Giao diện mô phỏng gọi, tắt micrô, tạm dừng video, thu nhỏ và kết thúc. Kiểm tra cuộc gọi đến không tự trả lời. Không mở thiết bị thật và không gọi tới tài khoản khác.
- Module signal đã qua các bài thử cục bộ và kiểm tra bằng `go vet`. Chưa kiểm tra khả năng trao đổi tin mã hóa với máy chủ Zalo thật.
- Gói Windows và Linux được đối chiếu từng tệp với thư mục phát hành. Không đóng gói phiên hay lịch sử. Sau khi build, xem `dist/SHA256SUMS.txt`.

## Hình ảnh và giới hạn

[Đăng nhập với QR mẫu](sample-login.png) · [Chat cá nhân](sample-chat.png) · [Soạn tin](sample-editor.png) · [Menu chuột phải](sample-menu.png) · [Chat nhóm](sample-group.png) · [Tạo nhóm](sample-create.png) · [Thành viên](sample-members.png) · [Tiếng Việt và emoji](sample-fonts.png) · [Giao diện tối](sample-dark.png)

[Quản lý nhóm](sample-management.png) · [Mở quyền thành viên](sample-permissions.png) · [Bình chọn](sample-poll.png) · [Chụp vùng chat](sample-crop.png) · [Nhắc tên](sample-mention.png) · [Định dạng](sample-format.png) · [Sticker](sample-stickers.png) · [Gọi thử](sample-call.png) · [Tìm mọi hội thoại](sample-all-search.png)

[Kết quả kiểm tra tài nguyên](assets-verified.txt) đối chiếu trực tiếp với pc-dist trong dự án. Logo SVG, biểu tượng ICO và 5 tệp phông chữ trùng từng byte. Ảnh cửa sổ trùng toàn bộ điểm ảnh RGBA của biểu tượng gốc 256 × 256. Đã kiểm tra 1.341 mã emoji ứng với 1.318 tệp PNG. Có thể chạy lại bằng `python tools/check_assets.py` khi có thư mục app gốc và Pillow.

QR trong ảnh chỉ chứa văn bản thử. Mọi ảnh chat dùng dữ liệu mẫu. Giao diện dùng tài nguyên từ bộ Zalo PC trong dự án, chưa kiểm chứng trùng từng điểm ảnh. Chưa xác minh đồng bộ trọn lịch sử điện thoại, E2EE đầy đủ hoặc cuộc gọi hai chiều với ứng dụng chính thức. Chat cá nhân dựa vào dữ liệu gần nhất và lịch sử nhận trên máy. Gọi đến chỉ hỗ trợ một đối một. Chuyển tiếp gửi lại nội dung văn bản. Tệp gửi giới hạn 8 MiB.

## Chạy lại trên Windows

Từ thư mục zalo-go, chạy trong PowerShell. Các lệnh đo dùng dữ liệu mô phỏng và thư mục lịch sử tạm. Kết quả mặc định nằm trong dist.

```powershell
.\build.ps1
.\tools\measure.ps1
.\tools\measure.ps1 -RepeatOnly -LogPath .\dist\load-windows-repeat.txt
```

Sau khi cập nhật đủ năm nhật ký trong docs, chạy `python tools/report.py` để kiểm tra số lượng và tạo lại báo cáo.
