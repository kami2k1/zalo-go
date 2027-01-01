# Zalo Go

Ứng dụng nhắn tin desktop cho Windows và Linux x86-64, viết bằng Go và SDL2. Phần kết nối máy chủ dùng [zalo-api](https://github.com/kami2k1/zalo-api).

> [!WARNING]
> **Đây là dự án cộng đồng không chính thức, độc lập với Zalo và VNG.** Zalo và VNG không phát hành, tài trợ hay bảo chứng cho dự án này. Giao thức có thể thay đổi, dẫn đến lỗi đăng nhập, thiếu tin hoặc gián đoạn dịch vụ. Hãy bắt đầu bằng dữ liệu mẫu và chỉ thử trực tuyến với tài khoản được phép sử dụng. Không gửi mã QR đăng nhập, cookie, khóa phiên hay nội dung trò chuyện cho người khác.

[Đóng góp](CONTRIBUTING.md) · [Bản đồ JS ↔ Go](map.md) · [Đối chiếu JavaScript của Zalo PC](docs/PC-REFERENCE.md) · [Báo lỗi bảo mật](SECURITY.md) · [MIT](LICENSE)

[Sơ đồ mã nguồn](docs/ARCHITECTURE.md)

## Bắt đầu từ mã nguồn

Cần Go 1.27.1 trở lên và SDL2. Thử ngoại tuyến trước bằng chế độ `sample`.

```sh
git clone https://github.com/kami2k1/zalo-go.git
cd zalo-go
go mod download
go test ./internal/inbox ./internal/storage ./internal/syncwire ./internal/photo ./internal/search
go build -trimpath .
```

Trên Windows, chạy `.\build.ps1` bằng PowerShell với Python 3 để lấy SDL2 đã kiểm tra SHA-256 và tạo gói trong `dist`. Chạy `.\dist\Du-lieu-mau.cmd` để thử ngoại tuyến. Trên Linux, cài SDL2 rồi chạy `./zalo-go sample`.

Sau khi build trên Windows, biên dịch bộ kiểm thử giao diện vào cùng thư mục với `SDL2.dll`. Các bài dùng tài khoản thật cần bật riêng.

```powershell
go test -count=1 ./internal/inbox ./internal/storage ./internal/syncwire ./internal/photo ./internal/search
go test -c -o dist/ui-check.exe ./internal/desktop
$env:TEST_GPU='1'
$env:SDL_AUDIODRIVER='dummy'
& .\dist\ui-check.exe '-test.count=1' '-test.timeout=780s'
```

Bản này dùng trực tiếp [bộ tài nguyên trong repo](docs/LOCAL-ASSETS.md), gồm logo, phông chữ, biểu tượng, ảnh mẫu, emoji, âm báo và WASM cho đồng bộ V2. Không cần cài Zalo PC hay chép thêm tài nguyên để build. Trên Windows, `.\build.ps1` tạo cả biểu tượng EXE. Nếu tự chạy `go build`, chạy `go run ./tools/icons` trước để tạo tài nguyên Windows.

Mã do dự án phát triển sử dụng [MIT](LICENSE). Xem [ghi chú tài nguyên bên thứ ba](THIRD_PARTY.md) và [nguồn ảnh mẫu](photos.md).

## Đồng bộ tin nhắn

**F5** tải bù tin từ máy chủ. Khi có kho lịch sử trên máy, ứng dụng tiếp tục các trang còn thiếu sau khi khởi động lại. Bảng tiến độ cho biết số nhóm đã tải xong, số trang, số tin mới sau khi lọc trùng và lý do nếu còn thiếu dữ liệu. Nhấn F5 nhiều lần trong lúc tải chỉ xếp thêm một lượt kiểm tra.

**Đồng bộ từ điện thoại** nằm trong **Cài đặt → Đồng bộ và sao lưu**. Chọn **Tự động**, **V1** hoặc **V2**. PC hiển thị tín hiệu cuối, thời gian chờ còn lại và số byte đã nhận. Mã V2 5 cho phép bỏ qua xác nhận, chưa cho biết điện thoại đã gửi tệp. V2 lấy thời hạn chờ gói theo tài khoản, mặc định 10 giây nếu thiếu cấu hình. Tín hiệu đang hoạt động của đúng phiên có thể gia hạn thời gian chờ. Khi điện thoại báo tạm dừng, PC gửi lệnh đánh thức và chờ tối đa 180 giây. Khi mở lại, PC kiểm tra lần đồng bộ trước và xử lý xác nhận hoặc dọn phiên còn dở. Bạn có thể xem riêng lần đồng bộ gần nhất của V1 và V2, kể cả khi lượt sau dùng giao thức khác. Giai đoạn chuẩn bị gói trên điện thoại không cung cấp phần trăm. Khi tải gói có kích thước xác định, PC hiển thị phần trăm của gói đó.

Nếu đồng bộ dừng ở 0 byte, chọn **Sao chép chẩn đoán** để xem các lệnh, thời điểm, mã trạng thái và bộ đếm. Xem [cách đọc tín hiệu và các giới hạn](https://github.com/kami2k1/zalo-go/blob/main/docs/DESKTOP-SYNC-CALL-REVIEW.md). V1 đọc được JSON và SQLite `ChatContent`. Trên Windows x64, V1 cũng hỗ trợ `$zdb/ZDB4` qua bộ đọc có sẵn của Zalo PC 26.12.20 hoặc 26.12.10 cùng Node.js 24.21.0 x64. Ứng dụng kiểm tra chữ ký và phiên bản của hai thành phần trước khi chạy. Nếu thiếu bộ đọc tương thích, có thể chọn V2. WASM cho V2 đã có sẵn trong repo.

**Tin cũ và My Documents.** V1 tải gói sao lưu từ điện thoại. V2 lấy danh sách hội thoại rồi nhận tin theo từng lô. Ứng dụng kiểm tra các lô, lưu dữ liệu và gửi xác nhận. Nếu điện thoại khai báo phạm vi thời gian, ứng dụng kiểm tra các khoảng còn thiếu trước khi xác nhận. Khi không có phạm vi này, PC chỉ có thể kiểm tra những gói đã nhận. Trước khi báo thành công trên màn hình, ứng dụng còn cập nhật danh sách chat, trang tin đang mở và lịch sử My Documents. Tải lại phần hiển thị không gửi lại xác nhận đồng bộ.

Số gói đã nhận và số tin đã lưu có thể tăng khi điện thoại vẫn đang truyền. Nếu thiếu số thứ tự gói hoặc chưa nhận được dấu kết thúc cần thiết, PC giữ các tin đã ghi và báo phần còn thiếu. Xác nhận hoàn tất chỉ áp dụng cho phạm vi điện thoại trả về trong lượt đó.

Khi đăng nhập, ứng dụng tự kiểm tra dữ liệu V2 từ các bản cũ. Nếu tin được lưu theo mã điện thoại thay vì mã hội thoại trên PC, ứng dụng sẽ ghép lại trong nền theo từng trang. Kho lớn có thể mất nhiều phút. Có thể đóng ứng dụng và mở lại để tiếp tục. Nhóm chưa xác minh được tư cách thành viên vẫn được giữ riêng. Quá trình này tôn trọng mốc xóa hội thoại và tin đã thu hồi.

Ghim một **hội thoại** lên đầu danh sách và ghim một **tin nhắn** bên trong cuộc trò chuyện là hai thao tác độc lập. Bấm tin ghim để tới tin gốc. Nếu tin gốc không còn trong lịch sử và bảng ghim vẫn có nội dung, ứng dụng mở bản xem trước. Trong My Documents, menu của tin nhắn có **Xóa** và không có **Thu hồi**.

[Theo dõi lỗi V1/V2](https://github.com/kami2k1/zalo-go/issues/1) · [Theo dõi lỗi GetLastMsgs](https://github.com/kami2k1/zalo-api/issues/1)

## Đối chiếu với Zalo PC

- [Bản đồ từng file JS sang Zalo Go và core](map.md) có vị trí trong bản gốc, file tương ứng của hai dự án, test và danh sách phần chưa rà.
- [Tra ngược từ file Go](docs/JS-GO.md) khi đã biết nơi cần sửa. Mỗi dòng dẫn đến ghi chú đối chiếu với JS và bài kiểm thử liên quan.
- [Kiểm tra giao diện và API theo màn hình](docs/API-SCREEN-AUDIT.md) gồm đường dẫn, mã lệnh, vị trí gọi từ Go và các trường hợp chưa xác minh.
- [Hành vi khi dùng](docs/API-STATE-AUDIT.md) mô tả cách kiểm tra gợi ý sticker, chia sẻ, xóa hội thoại, rời nhóm, tách cửa sổ, xác nhận đã xem và khôi phục đồng bộ.

## Chạy trên Windows

Giải nén cả gói vào một thư mục. Giữ SDL2.dll cạnh ZaloGo.exe.

- Mở **Du-lieu-mau.cmd** để xem giao diện và thử các thao tác hoàn toàn ngoại tuyến. Thay đổi sẽ được giữ lại trong sample.db.
- Mở **ZaloGo.exe** để dùng tài khoản của bạn. Đóng phiên Zalo Go cũ trước khi mở bản mới để tránh hai tiến trình cùng dùng một tài khoản. Nếu có phiên hợp lệ, ứng dụng sẽ thử khôi phục. Khi cần, dùng Zalo trên điện thoại quét mã QR đang hiện trong cửa sổ và xác nhận.
- Chạy `ZaloGo.exe login --private` khi muốn bỏ qua phiên trên máy và không lưu lịch sử hoặc phiên mới.
- Thêm `--gpu` để dùng Direct3D 11. Chế độ mặc định vẽ bằng CPU để tiết kiệm bộ nhớ.

## Chạy trên Linux

Cần phiên desktop có SDL2 với thư viện libSDL2-2.0.so.0. Ví dụ trên Debian và Ubuntu có thể cài bằng `sudo apt install libsdl2-2.0-0`. Zenity hoặc KDialog cung cấp hộp chọn tệp. Có thể kéo thả trực tiếp nếu không có hai công cụ này.

```sh
tar -xzf zalo-go-linux-amd64.tar.gz
./zalo-go sample
./zalo-go login
./zalo-go login --private
```

Mỗi dòng chạy ứng dụng là một chế độ riêng. Thêm `--gpu` để thử OpenGL. Khi gặp trình kết xuất OpenGL bằng phần mềm, ứng dụng quay lại SDL software.

## Thao tác

| Thao tác | Tác dụng |
| --- | --- |
| Ctrl+F | Tìm hội thoại theo tên hoặc tin gần nhất |
| Ctrl+K | Tìm tin đã lưu trong mọi hội thoại đã tải, hỗ trợ tiếng Việt không dấu. Chọn một kết quả để đọc đoạn chat xung quanh |
| Ctrl+Shift+F | Tìm tin trong cuộc trò chuyện. Có thể gõ không dấu, nhấn Enter để tìm tiếp hoặc Shift+Enter để tìm ngược. Khi bật lưu dữ liệu, ứng dụng tìm cả trong lịch sử đã mã hóa của hội thoại trên máy |
| Ctrl+G | Mở lịch của hội thoại. Ngày có chấm là ngày có tin đã lưu. Dùng mũi tên, Page Up, Page Down và Enter hoặc bấm vào ngày để mở tin cuối ngày |
| Page Up, Page Down | Cuộn qua các tin nhắn. Ctrl+End khi không soạn tin để về cuối cuộc trò chuyện |
| Bấm nội dung trích dẫn | Đi tới tin gốc khi còn mã tin và lịch sử trên máy |
| Chuột phải → Chọn nhiều tin nhắn | Bấm để chọn hoặc bỏ từng tin. Ctrl+A chọn các tin đang hiện, Ctrl+C sao chép, Delete xóa phía mình sau khi xác nhận, Esc hủy chọn. Có thể chuyển tiếp văn bản, ảnh, video, tệp, sticker, liên kết, vị trí, thoại và GIF theo thứ tự thời gian |
| F5 | Tải bù tin khi máy tắt, xem số tin đã nhận và thử lại nếu còn thiếu dữ liệu |
| Ctrl+Shift+O | Mở hội thoại đã chọn trong cửa sổ riêng. Nhấp đúp vào dòng hội thoại vẫn giữ chat trong cửa sổ chính |
| Ctrl+D | Chuyển sáng hoặc tối |
| Enter, Shift+Enter | Gửi tin hoặc xuống dòng |
| Bấm, kéo hoặc nhấp đúp trong ô soạn | Đặt con trỏ, bôi đen một đoạn hoặc chọn một từ |
| Shift + phím mũi tên, Home, End | Chọn chữ hoặc di chuyển trong dòng. Giữ Ctrl để chuyển theo từ hoặc về đầu và cuối bản nháp |
| Ctrl+A, Ctrl+C, Ctrl+X, Ctrl+V | Chọn tất cả, sao chép, cắt hoặc dán. Cũng có thể dùng menu chuột phải trong ô soạn |
| Ctrl+Z, Ctrl+Y | Hoàn tác hoặc làm lại tối đa 32 thao tác trong bản nháp hiện tại. Lịch sử hoàn tác được xóa khi gửi thành công vào hàng đợi hoặc chuyển hội thoại |
| Chuột phải vào hội thoại | Ghim, đánh dấu đã đọc hoặc chưa đọc, tìm tin, tắt hoặc bật thông báo |
| Hai biểu tượng cạnh ô tìm kiếm | Thêm bạn hoặc tạo nhóm. Khi tạo nhóm, chọn ít nhất hai người. Có thể bỏ trống tên nhóm |
| Bấm vào số thành viên dưới tên nhóm | Xem và tìm thành viên, chọn một người để mở trò chuyện |
| Bảng thông tin bên phải | Bấm tên nhóm để đổi tên, chọn thêm thành viên, ghim hoặc tắt thông báo |
| Biểu tượng danh thiếp trong thanh soạn tin | Chọn tối đa 9 danh thiếp trong danh bạ rồi xác nhận người nhận trước khi gửi. Luồng từ thanh soạn mặc định kèm số nếu hồ sơ có số |
| Chuột phải vào tin | Trả lời, sao chép, mở nội dung, ghim, thả cảm xúc, chuyển tiếp văn bản hoặc thu hồi tin của mình |
| Cuộn lên hoặc xuống | Đọc các trang lịch sử theo cả hai chiều. Nút mũi tên dưới cửa sổ đưa về tin mới nhất |
| Chuyển tiếp hoặc xem danh sách ghim | Khi có hơn 12 mục, gõ để lọc danh sách rồi dùng phím mũi tên và Enter để chọn. Bấm tin ghim để tới vị trí của tin trong lịch sử nếu còn trên máy |
| Kéo thả ảnh hoặc tệp | Kiểm tra tên tệp và người nhận, xác nhận trước khi gửi |
| Chia sẻ màn hình trong cuộc gọi | Chọn màn hình hoặc cửa sổ, có thể bật riêng âm thanh hệ thống. Nguồn mất hoặc cuộc gọi kết thúc sẽ dừng encoder |

Trong chế độ mẫu, thao tác thêm bạn tạo liên hệ trong cơ sở dữ liệu mẫu. Với tài khoản trực tuyến, nhập số điện thoại hoặc @tên tài khoản để tra cứu. Có thể chọn Nhắn tin để mở hội thoại mà không gửi lời mời. Danh sách mời vào nhóm và gửi danh thiếp dùng bạn bè đã tải từ tài khoản. Với nhóm lớn, ứng dụng tải thêm tên của những thành viên gần vị trí đang xem. Tìm theo tên chỉ áp dụng cho các tên đã tải được.

Có thể tắt thông báo trong 1 giờ, 4 giờ, đến 8 giờ sáng hoặc cho đến khi bật lại. Trạng thái này được đồng bộ với tài khoản khi trực tuyến. Thao tác kết bạn, tạo hoặc sửa nhóm, mời thành viên, gửi tin, thu hồi, thả cảm xúc và ghim có thể thay đổi dữ liệu tài khoản. Dấu chưa đọc thủ công đồng bộ qua thư viện zalo-api. Xóa dấu này bằng menu chuột phải. Thao tác đó không gửi xác nhận đã xem cho người khác. Tệp gửi tối đa 8 MiB do thư viện đang giữ nội dung multipart trong RAM. Chuyển tiếp văn bản gửi lại nội dung cho người nhận đã chọn.

## Các công cụ trong cửa sổ trò chuyện

- Bấm **…** ở thanh soạn để mở bình chọn, danh sách ảnh và tệp, ghi âm, tiện ích nhóm, công việc và đồng bộ. Dùng **Ctrl+M** để nhắc thành viên. Bôi đen rồi nhấn **Ctrl+B**, **Ctrl+I**, **Ctrl+U** hoặc **Ctrl+Shift+S** để đổi kiểu chữ. Khi không bôi đen, định dạng áp dụng cho nội dung hiện có. Trả lời trích dẫn hiện chỉ nhận chữ thường và nhắc tên.
- Chuột phải vào hội thoại để đặt thẻ, quản lý lời mời, quyền thành viên hoặc cài đặt tin tự xóa. Bấm **…** cạnh nút Phân loại để mở danh bạ và quản lý lời mời. Bấm ảnh tài khoản để sửa trạng thái và chọn ảnh đại diện. Các thao tác thay đổi tài khoản có hộp xác nhận.
- Bấm biểu tượng chụp màn hình để mở lớp chọn phủ trên toàn bộ desktop ảo. Kéo chọn vùng ở màn hình đang trỏ tới, dùng Ctrl+1..9 để chọn nhanh màn hình, rồi xác nhận gửi hoặc lưu. Nhấn Esc để hủy. Tệp nhận được lưu trong Downloads/ZaloGo. Giới hạn tải xuống 256 MiB. Mở tệp từ trình quản lý tệp của hệ điều hành sau khi kiểm tra nguồn.
- Nhắc việc chỉ xuất hiện khi ứng dụng đang mở. Ghi chú, công việc, tin đã lưu và thẻ cục bộ nằm trong dữ liệu từng tài khoản. Phiên riêng tư chỉ giữ các mục này trong RAM. Thẻ và tin nhắn nhanh trên tài khoản có mục quản lý riêng.
- Để nhập thêm tin nhóm, mở **Đồng bộ tin nhắn → Tải lịch sử nhóm**. Mỗi lượt đọc tối đa 20 trang, mỗi trang yêu cầu 50 tin. Vị trí tải được mã hóa riêng cho từng nhóm và lưu cùng giao dịch với trang tin. **Đồng bộ nhiều nhóm** cho phép chọn tất cả kết quả đang lọc, tải một lượt ở bảng hiện tại hoặc tải nền. Chế độ **Tải nền đến hết lịch sử nhóm** luân phiên các nhóm cho đến khi máy chủ hết trang. Đóng bảng vẫn tiếp tục tải. Có thể tạm dừng, mở lại app rồi chọn tiếp tục từ hàng đợi đã lưu. Nhóm gặp lỗi được đưa vào phần cần thử lại. Hàng đợi có mục xem và bỏ từng nhóm. Tìm lịch sử đã tải bằng Ctrl+Shift+F hoặc Ctrl+K.
- Trong **Cài đặt → Thông báo**, có thể ẩn tên, tạm ngưng báo tin trong 1 giờ, 4 giờ hoặc đến 8 giờ sáng mai. Bấm thông báo trong ứng dụng để mở hội thoại. Khi cửa sổ ở nền, biểu tượng có thể nháy nếu hệ điều hành và SDL hỗ trợ. Không hiển thị nội dung tin trong thông báo.
- **Thông tin tin nhắn** trong menu chuột phải hiển thị giờ gửi, thời hạn tự xóa và trạng thái đã nhận hoặc đã xem nếu core có dữ liệu. Bấm vào số cảm xúc để xem người thả. Số người và cảm xúc chỉ gồm sự kiện ứng dụng ghi nhận trong phiên. Một số thành viên có thể chưa có tên.
- Trong **… → Gửi liên kết**, nhập địa chỉ HTTP hoặc HTTPS và tiêu đề tùy chọn. Bấm tin chứa liên kết để xem địa chỉ, sao chép hoặc lưu. Mở bằng trình duyệt cần xác nhận riêng. Liên kết mời nhóm Zalo có thêm mục xem nhóm.
- **… → Ảnh, video và tệp** có bộ lọc theo loại, người gửi, tên và ngày trên từng trang. Chọn một mục để xem, tải hoặc quay về tin gốc. Chế độ lưu lịch sử tìm trong cả kho mã hóa đã tải. Liên kết tải từ máy chủ có thể hết hạn.

## Những phần mới trong bản native

- Hai mục **Ưu tiên / Khác** dùng trạng thái trên tài khoản. Menu chuột phải có thể chuyển hội thoại giữa hai mục.
- **Quản lý nhóm → Thành viên** có chọn nhiều người để xóa hoặc chặn tham gia nhóm. Danh sách chờ duyệt có chọn nhiều để đồng ý hoặc từ chối. Danh sách chặn có phân trang và chọn nhiều để bỏ chặn. Quyền được đọc lại trước thao tác hàng loạt. Trưởng nhóm có thêm mục giải tán sau khi nhập chính xác tên nhóm. Menu nhóm có rời nhóm trong im lặng.
- Khi mở **Rời nhóm**, ứng dụng kiểm tra theo mã nhóm. Nếu máy chủ xác nhận nhóm đã giải tán hoặc tài khoản đã rời nhóm, mục cũ được ẩn khỏi danh sách và lịch sử trên máy vẫn được giữ. Lỗi mạng hoặc nhóm trùng tên không làm thay đổi tư cách thành viên.
- **Tùy chọn liên hệ → Mời vào nhiều nhóm** cho chọn nhiều nhóm và xem kết quả từng nhóm. Khi máy chủ chưa trả xác nhận cho một nhóm, ứng dụng giữ trạng thái chưa xác nhận.
- **… → Bảng tin** có danh sách ghi chú, nhắc hẹn và bình chọn, xem phản hồi, tham gia hoặc từ chối nhắc hẹn. Có thể sửa ghi chú và nhắc hẹn đơn giản của mình. **Quản lý ghim** hỗ trợ đổi thứ tự và chọn nhiều để bỏ ghim. Với tin nhóm chưa có trên máy, mở tin ghim hoặc trích dẫn sẽ thử tải đoạn tin tương ứng.
- Bảng emoji có nhóm, tìm bằng từ khóa tiếng Việt, mục gần đây và yêu thích. Chuột phải để thêm hoặc bỏ yêu thích. Mục gần đây và yêu thích lưu riêng từng tài khoản.
- **Sticker / GIF** có danh sách bộ sticker, GIF thịnh hành, danh mục, tìm kiếm, xem trước và gửi. Ảnh GIF có phát lại, tạm dừng và tiếp tục.
- **Công việc trên tài khoản** có các mục tôi giao, giao cho tôi, tôi theo dõi và hoàn thành. Có thể tạo, chọn người nhận hoặc theo dõi, đặt hạn, nhận việc, hoàn thành, mở lại và nhắc việc. Công việc cục bộ vẫn có mục riêng.
- Bấm ảnh tài khoản để sửa tên, ngày sinh, giới tính, trạng thái, xem ảnh đại diện cũ và dùng lại hoặc xóa ảnh cũ. Danh bạ có bạn đang hoạt động và bạn thân.
- **Thông tin tài khoản → Tin nhắn trả lời tự động** có tạo, sửa, xóa, bật tắt, chọn đối tượng và khung giờ hàng ngày, kể cả qua đêm. Quy tắc mới mặc định tắt. Lịch phức tạp đã có được giữ nguyên khi chỉ sửa nội dung hoặc trạng thái.
- **Thông tin tài khoản → Danh mục sản phẩm** có phân trang, tạo và đổi tên danh mục, xem sản phẩm, tạo, sửa, xóa sản phẩm, chọn ảnh và sắp xếp ảnh. Tính năng phụ thuộc quyền dịch vụ của tài khoản.
- **Cài đặt → Trạng thái nhắn tin** cho bật riêng đang soạn, đã nhận và đã xem. Khi chưa có tùy chọn lưu, đang soạn và đã nhận được bật mặc định, còn đã xem phụ thuộc quyền `display_seen_status` của máy chủ. Chỉ xác nhận đã xem khi tin mới thực sự nằm trong vùng chat đang xem, cửa sổ có tiêu điểm và không có bảng che. Lịch sử tải về và tin E2EE không phát xác nhận qua luồng này.
- **Cài đặt → Mã khóa ứng dụng** dùng mã sáu số riêng cho máy này, có Ctrl+L, đổi mã, tắt mã và hẹn tự khóa. Khi đã đặt mã, mở lại phiên lưu sẽ yêu cầu mã. Ghi nhớ mã trước khi bật. Tự khóa tạm ngưng trong cuộc gọi và ghi âm. Tin mới và đồng bộ nền tiếp tục khi giao diện khóa.
- **Danh bạ → Hội thoại ẩn** dùng PIN bốn số trên tài khoản để mở hoặc bỏ ẩn. Có thể đổi PIN tại đó. **Chuột phải hội thoại → Quyền riêng tư → Ẩn cuộc trò chuyện** dùng danh sách ẩn của tài khoản. PIN này độc lập với mã khóa sáu số của ứng dụng. Danh sách chat, kết quả tìm tin, mục chuyển tiếp và thông báo lọc hội thoại ẩn. Quyền xem được đóng lại sau ba phút hoặc khi khóa ứng dụng. Nếu chưa tải được trạng thái ẩn và không có bản lưu, vùng chat chờ tải lại danh sách.
- **Chọn nhiều tin nhắn** có thêm thu hồi các tin do bạn gửi. Ứng dụng xử lý lần lượt và giữ lại lựa chọn của những tin chưa xử lý. Máy chủ quyết định tin nào còn có thể thu hồi.
- Menu chuột phải dài có cuộn và hỗ trợ Home, End, Page Up, Page Down. Các ô nhập ở bảng chức năng có con trỏ, kéo chọn, Ctrl+A/C/X/V, hoàn tác và làm lại. Ô PIN che nội dung và không sao chép mã.

## Ảnh, video, ghi âm và cuộc gọi

- Bấm ảnh để mở trên nền tối. Dùng con lăn hoặc phím cộng và trừ để thu phóng, kéo ảnh để di chuyển, phím R để xoay, phím 0 để đặt lại. Hai phím mũi tên trái và phải chuyển ảnh trên trang. Esc đóng ảnh. Giới hạn nạp ảnh đầy đủ là 16 MiB và 24 triệu điểm ảnh.
- Khi xem album, các ô trong vùng nhìn thấy được ưu tiên tải. Nếu tải HD lỗi, ảnh đang xem vẫn được giữ lại. Sau khi mở lại ứng dụng, ảnh đã bấm lưu có thể dùng lại nếu tệp còn nguyên và đúng tài khoản, hội thoại, tin nhắn. Việc đồng bộ xong tin nhắn không bảo đảm máy chủ còn lưu mọi tệp ảnh cũ. Xem [kiểm tra ảnh và album](docs/MEDIA-REGRESSIONS.md).
- Chọn tối đa 20 tệp, mỗi tệp tối đa 8 MiB. Bấm từng mục để đổi thứ tự, loại bỏ, xem ảnh hoặc MP4, thêm chú thích hoặc chuyển sang gửi dưới dạng tệp. Các mục được gửi lần lượt sau khi xác nhận. Bấm Dừng để kết thúc sau tệp hiện tại. Nếu bị gián đoạn, kiểm tra tin đã gửi trước khi thử lại các mục còn lại.
- Ctrl+V trong ô soạn ưu tiên văn bản. Có thể dán ảnh để xem trước, thêm chú thích rồi xác nhận gửi. Windows còn hỗ trợ dán tệp từ Explorer. Trên Linux, dán ảnh PNG cần wl-paste trên Wayland hoặc xclip trên X11.
- Bấm micrô trên thanh soạn để ghi âm tối đa 60 giây. Nghe lại hoặc hủy trước khi gửi. Tệp thoại và video tối đa 64 MiB có thể phát trong ứng dụng, tùy định dạng. Phím cách để tạm dừng hoặc tiếp tục, M để tắt hoặc bật âm, Esc để quay lại. MP4 phân mảnh hoặc dùng codec đặc biệt có thể không phát được.
- SDL2 phụ trách giao diện, thu micrô và phát loa. Ghi âm, phát video, phát tin thoại và gọi trực tuyến cần **FFmpeg** trong PATH để xử lý codec và camera. Gói ứng dụng không kèm FFmpeg. Không cần FFplay. Windows dùng DirectShow, Linux dùng V4L2. Chọn micrô, loa và camera tại **Cài đặt → Âm thanh và cuộc gọi**. Lựa chọn áp dụng từ lần dùng tiếp theo.
- Trong cuộc gọi, M bật hoặc tắt micrô, S bật hoặc tắt loa, V bật hoặc tắt camera và Ctrl+Enter kết thúc cuộc gọi. Tắt camera dừng tiến trình thu hình. Esc thu nhỏ, bấm biểu tượng gọi ở thanh trái để mở lại. Chế độ mẫu chỉ mô phỏng cuộc gọi, không mở thiết bị.
- **Cuộc gọi → Lịch sử cuộc gọi** hiển thị tối đa 250 mục trên máy. Có thể lọc cuộc gọi nhỡ, mở chat, gọi lại hoặc xóa từng dòng. Cuộc gọi đi nhóm mời tối đa 10 người. Mic, camera và chia sẻ màn hình có trạng thái riêng, âm thanh hệ thống chỉ bật sau khi người dùng chọn. Chưa xác nhận khả năng gọi hai chiều với ứng dụng Zalo thật.

## Dữ liệu trên máy

- **Cài đặt → Tin nhắn → File được lưu tại thư mục → Thay đổi** đặt nơi tải tệp theo tài khoản. Bấm đường dẫn để mở thư mục. Tải trực tiếp sẽ báo lỗi nếu ổ đã chọn không còn kết nối. Đổi nơi tải tệp không di chuyển dữ liệu trò chuyện.
- Khi tài khoản cho phép nhận dạng chữ trong trình xem ảnh, ứng dụng dùng Windows.Media.Ocr hoặc Tesseract cục bộ. Chất lượng phụ thuộc ngôn ngữ đã cài trên máy.
- Windows lưu trong `%LOCALAPPDATA%\ZaloGo`. Tệp cookies.json chứa phiên do Windows DPAPI bảo vệ theo người dùng. Khóa mã hóa lịch sử cũng dùng DPAPI.
- Mở `ZaloGo.cmd --profile 1` và `ZaloGo.cmd --profile 2` để chạy hai hồ sơ riêng. Có thể thêm `--profile 1` sau đường dẫn EXE trong ô **Target** của lối tắt Windows. Mỗi hồ sơ có phiên đăng nhập, lịch sử, bản nháp và cài đặt riêng. Hai lối tắt trỏ cùng thư mục sẽ dùng chung một tiến trình. Mở ứng dụng không có tham số để dùng hồ sơ mặc định.
- Trong **Cài đặt → Quản lý dữ liệu → Đổi thư mục**, bấm **Chọn thư mục** hoặc nhập đường dẫn tới thư mục trống. Ổ đích cần đủ dung lượng cho bản sao và còn dư ít nhất 1 GiB. Bấm **Lưu**, thoát hoàn toàn rồi mở lại. Ứng dụng sao chép riêng hồ sơ hiện tại khi cơ sở dữ liệu đã đóng. Nếu đích đầy hoặc không còn truy cập được, ứng dụng báo lỗi và tiếp tục dùng thư mục cũ. Hãy kiểm tra lịch sử ở đích mới trước khi tự dọn bản cũ.
- Tham số `--data-dir` chỉ định trực tiếp thư mục dùng cho lần chạy này, chẳng hạn `ZaloGo.exe --profile=work --data-dir D:\ZaloData\Work`. Bỏ tham số này nếu muốn chuyển dữ liệu qua Cài đặt.
- Linux lưu trong `$XDG_CONFIG_HOME/ZaloGo` hoặc `~/.config/ZaloGo`. Tệp phiên và khóa có quyền 0600. Phiên Linux là JSON chưa mã hóa. Người có quyền đọc thư mục này có thể sử dụng phiên hoặc khóa.
- Lịch sử mỗi tài khoản có thư mục riêng. Nội dung bản ghi và bản nháp dùng AES-GCM. Thời điểm và thông tin chỉ mục vẫn có thể đọc được trong cơ sở dữ liệu. Không gửi thư mục dữ liệu cho người khác.
- Bộ nhớ tạm RAM giữ khoảng 2 MiB tin gần nhất. SQLite mặc định giữ toàn bộ lịch sử đã tải. Trong **Lịch sử trên máy** có thể giới hạn bộ nhớ đệm ở khoảng 100.000 tin. Khi đó ứng dụng chỉ dọn theo lô các tin nhóm cũ tải từ máy chủ, giữ lại tin đã đồng bộ từ điện thoại, trò chuyện riêng và Cloud của tôi. Lựa chọn giới hạn đã lưu vẫn có hiệu lực. Việc đổi giới hạn không khôi phục các tin đã dọn trước đó. Bản nháp và tùy chọn được tự lưu định kỳ và lưu lại khi đóng bình thường. Nội dung bản nháp giữ định dạng, người được nhắc và mức ưu tiên. Với tin trả lời thông thường, ứng dụng chỉ lưu mã tin gốc rồi tra lại nội dung khi mở bản nháp. Tin đã thu hồi hoặc không còn trong lịch sử sẽ không khôi phục được phần trích dẫn. Lịch sử hoàn tác chỉ ở trong bộ nhớ. Tin tự hết hạn và tin E2EE không được đưa vào lịch sử này. Sau khi gửi, bản xem trước từ biên nhận chỉ nằm trong RAM đến khi nhận sự kiện đầy đủ hoặc đồng bộ được tin. Tin chưa xác nhận có thể thiếu trong lịch sử khi mở lại.
- **Cài đặt → Quên phiên trên máy** xóa phiên và dữ liệu cục bộ của tài khoản đang mở rồi đóng ứng dụng. Thao tác này không xóa tin trên máy chủ.
- Ứng dụng lưu tên và phần xem trước hội thoại trong kho mã hóa để khôi phục danh sách sau khi mở lại. Việc khôi phục này không tạo thông báo hoặc xác nhận đã xem.
- **Cài đặt → Dữ liệu trên máy** hiển thị dung lượng tệp và số tin đã lưu theo hội thoại. Chuột phải hội thoại có **Dữ liệu trò chuyện** để xem khoảng thời gian và xuất lịch sử đã tải thành JSONL. Tệp xuất nằm trong Downloads/ZaloGo/Exports, chứa nội dung đọc được. Ảnh và tệp gốc không được tải thêm. Xuất theo từng trang, có thể dừng và tệp dở được bỏ đi. Tệp đã xuất là bản chụp tại thời điểm xuất, không tự cập nhật khi có tin bị thu hồi sau đó.
- Chế độ mẫu có cơ sở dữ liệu độc lập. Gói phát hành chỉ chứa chương trình, SDL2 và tài liệu.

## Phạm vi hiện tại

Lịch sử nhóm được tải theo trang và ghép với tin mới, chống trùng theo mã tin. Khi đọc sâu trong lịch sử đã lưu, ứng dụng giữ tối đa 128 tin trong khung cuộn và đọc lại trang từ SQLite theo nhu cầu. Tìm kiếm chạy trong nền, giải mã theo trang và dừng sau 20 giây nếu chưa có kết quả. Chat cá nhân dùng tin mới, dữ liệu gần nhất do core trả về và lịch sử đã nhận trên máy này. V1 với `$zdb/ZDB4` phụ thuộc bộ đọc Windows x64 nêu ở trên. V2 dùng WASM trong repo. E2EE vẫn không được đưa vào kho lịch sử thường. Các thao tác đọc hồ sơ, lấy lịch sử nhóm và tìm gợi ý sticker đã được kiểm tra trên tài khoản thật. Còn cần kiểm tra việc nhận trọn lịch sử từ điện thoại, cuộc gọi hai đầu và nhiều màn hình vật lý. Bộ kiểm thử mặc định chạy tách biệt với tài khoản thật. Bản công khai dùng cùng bộ tài nguyên với bản phát triển. Mức độ tương thích với Zalo PC có thể thay đổi theo phiên bản. Xem bảng phạm vi trong FEATURES.md. Quyền quản trị nhóm và dịch tin phụ thuộc tài khoản. Tìm toàn bộ đọc tối đa 50 kết quả mỗi trang theo thứ tự ghi vào máy, có nút xem thêm. Ô soạn giới hạn 4.096 byte UTF-8. Ảnh được nạp theo nhu cầu từ máy chủ ảnh được hỗ trợ với giới hạn kích thước. Không phải mọi định dạng đính kèm đều có bản xem trước.
