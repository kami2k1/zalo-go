# Sơ đồ mã nguồn Zalo Go

[main.go](../main.go) chuyển mã bản build và commit sang [desktop.Run](../internal/desktop/run.go). Vì vậy các lệnh `go run . sample` và `go build .` vẫn chạy từ thư mục gốc.

## Tìm theo chức năng

| Khi cần sửa | Bắt đầu ở đâu | Phần xử lý riêng |
| --- | --- | --- |
| Đăng nhập và vòng lặp cửa sổ | [Đăng nhập](../internal/desktop/login.go), [sự kiện](../internal/desktop/events.go), [lịch vẽ](../internal/desktop/runtime_perf.go) | [Tài nguyên nhúng](../internal/resources/) |
| Tin mới, cuộn và chưa đọc | [Dòng tin](../internal/desktop/timeline.go), [cuộn](../internal/desktop/timeline_scroll.go), [đã xem](../internal/desktop/read_view.go) | [Hộp thư và phân trang](../internal/inbox/) |
| Lịch sử và F5 | [Kho tin](../internal/desktop/archive.go), [tải bù](../internal/desktop/offline_reload.go), [sự kiện mạng](../internal/desktop/sync.go) | [Kiểm tra ổ đĩa](../internal/storage/) |
| Chuyển tin từ điện thoại | [Bắt đầu](../internal/desktop/transfer_start.go), [nhận gói](../internal/desktop/transfer_receive.go), [trạng thái](../internal/desktop/transfer_ui.go) | [Định dạng gói V1 và V2](../internal/syncwire/) |
| Dán bảng, gửi ảnh và tệp | [Dán](../internal/desktop/paste.go), [bảng tính](../internal/desktop/paste_excel.go) | [Clipboard](../internal/clipboard/), [hộp chọn tệp](../internal/filedialog/) |
| Xem và tìm nội dung | [Nguồn ảnh](../internal/desktop/photo_source.go), [trình xem](../internal/desktop/photo_viewer.go), [gợi ý sticker](../internal/desktop/sticker_suggestion.go) | [Ảnh](../internal/photo/), [nhận chữ](../internal/ocr/), [tìm kiếm](../internal/search/) |
| Cuộc gọi | [Trạng thái cuộc gọi](../internal/desktop/calls.go), [giao diện](../internal/desktop/call_ui.go), [mic và camera](../internal/desktop/call_media_state.go) | [Core](https://github.com/kami2k1/zalo-api/tree/main/client) |

## Thêm chức năng và kiểm thử

Các tệp dùng chung trạng thái cửa sổ SDL nằm trong [internal/desktop](../internal/desktop/). Đặt bài kiểm thử cạnh mã tương ứng với hậu tố `_test.go`. Khi tách xử lý dữ liệu, truyền đầu vào cụ thể và trả kết quả cho desktop. Các gói xử lý riêng không nhập ngược desktop.

- Chạy `go test ./internal/syncwire ./internal/inbox` để thử định dạng gói và kho tin độc lập.
- Trên Windows chạy `.\build.ps1` để kiểm tra và đóng gói. [README](../README.md) hướng dẫn chạy riêng bộ SDL với DLL cùng thư mục.
- [Bản đồ JS](../map.md) liên kết chứng cứ với tệp Go. [Đối chiếu màn hình](API-SCREEN-AUDIT.md) ghi phạm vi đã kiểm tra và các phần còn thiếu.
- [Hướng dẫn đóng góp](../CONTRIBUTING.md) giải thích cách dùng core bên cạnh app qua go.work. Đặt `GOWORK=off` khi cần thử đúng phiên bản công khai ghi trong go.mod.

Tài nguyên thật nằm trong [internal/resources/assets](../internal/resources/assets/). Đường dẫn trong chương trình và [danh sách SHA-256](assets.sha256) vẫn bắt đầu bằng `assets/`. Biểu tượng EXE nằm tại [tools/app.ico](../tools/app.ico).
