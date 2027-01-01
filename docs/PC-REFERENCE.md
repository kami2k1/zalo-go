# Đối chiếu một hành vi với Zalo PC

Không cần cài Zalo PC để đọc mã Go hoặc sửa lỗi bằng dữ liệu giả. Khi cần xác nhận giao diện, sự kiện hoặc định dạng dữ liệu, hãy dùng bản [Zalo PC chính thức](https://zalo.me/pc) trên máy bạn có quyền sử dụng. Ghi lại phiên bản trong màn hình giới thiệu. Chỉ thực hiện việc trích xuất khi bạn có quyền làm vậy. Không cần đăng nhập để đọc các gói JS tĩnh.

## 1. Tìm đúng bản cài

Ví dụ sau dùng PowerShell, Node.js 24 và npm. Chạy trong một thư mục riêng ngoài hai repo. Nếu cài Zalo ở vị trí khác, thay đường dẫn đầu tiên.

```powershell
$install = Join-Path $env:LOCALAPPDATA 'Programs\Zalo'
Get-ChildItem -LiteralPath $install -Directory -Filter 'Zalo-*' |
  Select-Object Name, FullName
```

## 2. Trích xuất bản sao và định dạng JS

Thay `Zalo-26.10.20` bằng tên thư mục vừa tìm. Đoạn lệnh tạo thư mục riêng cho mỗi lần chạy, tránh ghi đè kết quả cũ. Nó chỉ đọc `resources\app.asar` và không chạy mã của Zalo. Không dùng thư mục dữ liệu tài khoản làm đầu vào.

```powershell
$version = 'Zalo-26.10.20'
$asar = Join-Path $install "$version\resources\app.asar"
if (!(Test-Path -LiteralPath $asar -PathType Leaf)) { throw 'Không thấy app.asar của bản đã chọn' }
$work = Join-Path $env:TEMP ("pc-reference-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
Set-Location -LiteralPath $work
npm init -y
npm install --ignore-scripts --no-audit --no-fund @electron/asar@4.3.1 prettier@3.9.10
if ($LASTEXITCODE) { throw 'Không cài được công cụ' }
npx --no-install asar extract "$asar" upstream
if ($LASTEXITCODE) { throw 'Không trích xuất được bản cài' }
$pc = Join-Path $work 'upstream\pc-dist'
$bundle = Get-ChildItem -LiteralPath $pc -Filter 'compact-app-pc*.js' -File |
  Sort-Object Length -Descending | Select-Object -First 1
if (!$bundle) { throw 'Bản này có cấu trúc khác. Kiểm tra thư mục upstream.' }
New-Item -ItemType Directory -Path study | Out-Null
Copy-Item -LiteralPath $bundle.FullName -Destination 'study\renderer.js'
npx --no-install prettier --no-config --no-editorconfig --parser babel --print-width 120 --write study/renderer.js
if ($LASTEXITCODE) { throw 'Không định dạng được bundle' }
Get-FileHash -LiteralPath $bundle.FullName -Algorithm SHA256
Write-Output $work
```

Các gói có thể nằm trong `pc-dist/lazy` hoặc `main-dist`. Muốn đọc một gói khác, chép đúng file sang `study` rồi chạy Prettier trên bản sao. Prettier chỉ định dạng lại JS đọc được. Nếu phiên bản đó đóng gói theo cách khác hoặc nội dung được bảo vệ, dừng tại đây và đối chiếu bằng hành vi giao diện. Giữ nguyên bản cài, tránh sửa gói hay chạy JS đã trích xuất.

## 3. Từ một lỗi đến một pull request

Ví dụ PC bỏ sót tin khi mở lại. Tìm điểm đọc mốc cuối của hàng đợi và nơi xử lý nhóm bị tràn. Lệnh sau chỉ in tên tệp và số dòng nên dùng được cả với JS một dòng dài.

```powershell
$inputs = @((Get-Item 'study\renderer.js')) + @(Get-ChildItem "$pc\lazy" -File -Filter '*.js')
$inputs | Select-String -SimpleMatch -Pattern 'doGetOffline','getLastActionIdsForSocket','getGroupHasMessageOffline','/api/conv/cm/grOfl' |
  Select-Object Filename, LineNumber
```

1. Ghi lại phiên bản, tên hàm, thứ tự sự kiện, trường bắt buộc và trạng thái mong đợi. Kiểm tra lại với bản gốc vì tên hàm và số dòng có thể đổi.
2. Đối chiếu logic mạng ở [client_events.go](https://github.com/kami2k1/zalo-api/blob/main/client/client_events.go) và xử lý giao diện ở [offline_reload.go](https://github.com/kami2k1/zalo-go/blob/main/offline_reload.go). Ví dụ, nếu mốc trên máy là `700` còn máy chủ thông báo `950`, hãy kiểm tra lần tải đầu có dùng mốc `700` hay không.
3. Viết ca kiểm thử bằng dữ liệu giả, mô tả lỗi trước khi sửa, thực hiện thay đổi Go nhỏ nhất rồi chạy lại. Tách PR theo repo nếu sửa cả hai và gắn liên kết chéo.
4. Chỉ gửi mô tả hành vi, mã tự viết và kết quả đã ẩn danh. Giữ trên máy các tệp ASAR, JS, mã đã định dạng, nhật ký và dữ liệu phiên. Bộ tài nguyên dùng để build đã có trong repo. Không chép mã của Zalo vào PR. Xóa bản trích xuất riêng khi không còn cần.

Tham khảo [Electron ASAR](https://github.com/electron/asar) và [Prettier CLI](https://prettier.io/docs/cli).
