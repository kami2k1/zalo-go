# Tài nguyên cho bản phát triển

`go build .` nhúng [Be Vietnam Pro và Material Icons](../assets/fonts/FONT-NOTICES.md) trong `assets/fonts/`. Bộ chữ có bốn độ đậm và hỗ trợ tiếng Việt. Biểu tượng thông dụng được ánh xạ trong `community_assets.go`. Logo thay thế và ảnh mẫu được tạo bằng `go run ./tools/sampleassets`. Các ảnh mẫu đã có sẵn trong repo. Bản này không kèm logo, âm báo, phông, emoji hoặc WASM của Zalo. Có thể thử giao diện ngoại tuyến và phát triển phần lớn chức năng mà không cần bản cài Zalo PC. Khi thiếu WASM, quá trình đồng bộ V2 cần thành phần đó sẽ báo lỗi.

Đã kiểm tra việc nhập cục bộ với bản PC 26.12.10. Các bài về tài nguyên gốc sẽ tự bỏ qua nếu thiếu tệp cần thiết. Chạy `go test -count=1 -timeout=360s ./...` từ thư mục ứng dụng để kiểm tra trên máy. Ưu tiên dùng dữ liệu giả.

## Đối chiếu giao diện trên máy cá nhân

Nếu có quyền sử dụng tài nguyên cục bộ, làm theo [hướng dẫn trích xuất bản PC](PC-REFERENCE.md). Giữ biến `$pc` trỏ đến `upstream\pc-dist` rồi quay về thư mục clone `zalo-go`. Dùng Python 3.10 trở lên.

```powershell
python tools/local_assets.py "$pc"
git status --short
go build -trimpath .
```

Công cụ chỉ sao chép các tài nguyên có tên đã biết vào đường dẫn được Git bỏ qua, tạo bảng emoji khi có dữ liệu nguồn và kiểm tra SHA-256 của WASM trước khi chép. Nếu bản cài khác phiên bản, một số tệp có thể không còn tương thích. Không tắt kiểm tra này để thử một tệp lạ. Font nhập thành công được ưu tiên theo từng kiểu chữ khi build lại. Logo ở màn hình đăng nhập có thể dùng SVG cục bộ. Biểu tượng ứng dụng và tệp EXE vẫn dùng hình của dự án. Âm thanh gốc không được nhập. Những bài kiểm thử cần bộ âm thanh riêng phải chạy trong môi trường có các tệp phù hợp.

Go nhúng thư mục `assets` vào tệp chạy. Không phát hành gói đã nhúng tài nguyên riêng, không đưa tệp trích xuất vào PR. Dùng một bản clone sạch khác để tạo gói công khai.
