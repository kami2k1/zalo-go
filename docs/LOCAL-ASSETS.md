# Tài nguyên của bản desktop

Mã nguồn đã kèm bộ tài nguyên dùng khi build trên máy phát triển. Không cần cài Zalo PC hoặc giải nén ASAR để chạy bản mẫu.

- Go nhúng nội dung `internal/resources/assets/` vào chương trình, gồm ảnh đại diện và ảnh mẫu, ảnh thu nhỏ, phông chữ, emoji, SVG, PNG, âm thanh và WASM đồng bộ V2.
- `tools/app.ico` là biểu tượng tệp EXE. `internal/resources/assets/app.png` dùng cho cửa sổ và khay hệ thống. `internal/resources/assets/logo-new.svg` dùng ở màn hình đăng nhập và khóa ứng dụng.
- Trên Windows chạy `.\build.ps1`. Script tạo tài nguyên EXE bằng `go run ./tools/icons`. Trên Linux dùng `go build -trimpath -o zalo-go .` rồi chạy `./zalo-go sample`.
- Chạy `go test -count=1 -run '^TestBundledDesktopAssets$' ./internal/desktop` để kiểm tra bộ tài nguyên. Danh sách SHA-256 nằm tại [assets.sha256](assets.sha256). Sau khi sửa tài nguyên có chủ đích, chạy `python tools/asset_manifest.py` để cập nhật và xem lại diff.
- Để đối chiếu ứng dụng PC, xem [hướng dẫn đọc JavaScript cục bộ](PC-REFERENCE.md). Có thể dùng `python tools/check_assets.py <đường-dẫn-pc-dist>` với bộ gốc cùng phiên bản và Python có Pillow. Script kiểm tra, không thực thi JavaScript.

Xem [nguồn ảnh mẫu](../photos.md) và [ghi chú bên thứ ba](../THIRD_PARTY.md). Không đặt tài liệu cá nhân, dữ liệu tài khoản hoặc mã đăng nhập vào `internal/resources/assets/` vì Go sẽ nhúng chúng vào ứng dụng.
