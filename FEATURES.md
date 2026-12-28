# Phạm vi chức năng của Zalo Go

Bảng này mô tả phần mã đã nối vào giao diện native. Bản Windows và Linux được biên dịch từ cùng nguồn Go, dùng phiên bản zalo-api ghi trong go.mod. “Đã có luồng” có nghĩa đã có màn hình và đường gọi core tương ứng. Trạng thái đó chưa xác nhận hoạt động với máy chủ và thiết bị Zalo thật.

| Nhóm chức năng | Phần đã có luồng | Phần còn thiếu hoặc chưa xác nhận |
| --- | --- | --- |
| Đăng nhập | QR, khôi phục phiên, tự lưu cookies.json, phiên riêng tư | Đã kiểm tra đọc phiên sẵn có. Chưa thử mọi nhánh đăng nhập mới |
| Danh sách hội thoại | Bạn bè, nhóm, tìm theo tên, ghim, dấu chưa đọc, Ưu tiên / Khác, phân loại, tắt thông báo | Chưa đối chiếu mọi trạng thái đồng thời từ nhiều thiết bị |
| Chat | Văn bản, nhắc tên, kiểu chữ, mức ưu tiên, trích dẫn, cảm xúc, ghim, chuyển tiếp nhiều loại tin, xóa phía mình, thu hồi | ACK và quyền máy chủ vẫn quyết định kết quả từng tin |
| Chọn nhiều tin | Sao chép, lưu văn bản, chuyển tiếp nhiều loại tin, xóa phía mình, thu hồi tin của mình | Xử lý tuần tự, kết quả phụ thuộc từng tin và quyền máy chủ |
| Dữ liệu cục bộ | SQLite mã hóa theo tài khoản, bản nháp, tìm theo hội thoại hoặc toàn bộ, lịch, thư viện ảnh và tệp, khôi phục tên và phần xem trước, xuất JSONL | Bản xuất không kèm tải toàn bộ tệp gốc và không phải gói khôi phục vào Zalo PC |
| Đồng bộ nhóm | Lịch sử thường và cloud theo trang, chống trùng, vị trí tải, chọn nhiều nhóm, hàng đợi nền lưu bền vững, tiếp tục sau khi mở lại | Tải đến hết chỉ gồm các trang máy chủ cho phép truy cập |
| Đồng bộ điện thoại | Hộp chọn V1/V2, tự động theo yêu cầu lúc đăng nhập, số byte và tiến độ từng gói, kết quả từng phiên bản, thử lại phần V2 còn thiếu theo cấu hình máy chủ, dọn phiên gián đoạn, gửi lại xác nhận, nhập JSON và SQLite ChatContent V1, V2 WASM | `$zdb/ZDB4` cần addon native x86 chính thức. Đã nhận và lưu gói V2 từ điện thoại thật. Chưa xác nhận toàn bộ phiên đến bước cuối |
| Mã hóa đầu cuối | Nhận diện và tránh ghi nội dung E2EE vào kho thường | Chưa hoàn thiện giao thức tương thích. Module Signal thử nghiệm hiện có chưa tương thích bản PC |
| Ảnh và tệp | Chọn nhiều, kéo thả, dán, xem trước, chú thích, đổi thứ tự, tải xuống | Mỗi tệp gửi giới hạn 8 MiB. Một số định dạng chưa có xem trước |
| Emoji, sticker, GIF | Bảng emoji, tìm kiếm, gần đây, yêu thích, bộ sticker, gợi ý theo cụm từ có hoạt ảnh và phát lại khi chọn, GIF thịnh hành và tìm kiếm, xem trước có hoạt ảnh | Kết quả trực tuyến và quyền nội dung phụ thuộc dịch vụ |
| Âm thanh và video | Ghi âm, nghe lại, phát tin thoại, video trong app, camera, chọn thiết bị | Cần FFmpeg ngoài gói. Một số codec và MP4 đặc biệt chưa hỗ trợ |
| Cuộc gọi | Một đối một, gọi nhóm đi, camera, micrô, loa, chia sẻ màn hình, âm thanh hệ thống opt-in, lịch sử cuộc gọi cục bộ | Chưa xác nhận gọi hai chiều với Zalo thật. Chưa nhận cuộc gọi nhóm đầy đủ |
| Danh bạ | Thêm bạn, lời mời nhận và gửi, gợi ý, danh sách chặn, bạn thân, đang hoạt động, nhóm chung | Chưa bảo đảm phân trang mọi loại danh sách |
| Quản trị nhóm | Thành viên, thêm, tên, ảnh, trưởng/phó nhóm, chuyển trưởng nhóm, xóa, chặn, duyệt, chọn nhiều, liên kết mời, quyền nhóm, rời im lặng, giải tán | Phụ thuộc dữ liệu thành viên và quyền tải được từ máy chủ |
| Bảng tin và ghim | Ghi chú, nhắc hẹn, danh sách, phản hồi, tham gia, từ chối, chỉnh sửa mục đơn giản, đổi thứ tự ghim, bỏ ghim nhiều mục | Chỉnh sửa mọi lịch lặp và mọi dạng ghi chú chưa đầy đủ |
| Bình chọn | Tạo, danh sách, chi tiết, bình chọn, đóng và lựa chọn theo core | Chưa xác nhận toàn bộ biến thể bình chọn mới |
| Công việc | Công việc trên tài khoản, giao, nhận, người theo dõi, hạn, hoàn thành, mở lại, nhắc và xác nhận | Giao diện native riêng chưa trùng giao diện Zalo PC |
| Tài khoản | Tên, ngày sinh, giới tính, trạng thái, ảnh đại diện, ảnh cũ | Các quyền và lỗi dịch vụ chưa được thử bằng tài khoản thật |
| Trả lời tự động | Tạo, sửa, xóa, đối tượng, khung giờ qua đêm, lịch hàng ngày, bật tắt | Giữ lịch phức tạp có sẵn, chưa có trình soạn mọi quy tắc lặp |
| Danh mục và sản phẩm | Danh mục, phân trang, sản phẩm, giá, mô tả, ảnh, sắp xếp ảnh, cập nhật và xóa | Phụ thuộc dịch vụ cho tài khoản kinh doanh |
| Quyền riêng tư | Tin tự xóa, chặn chia sẻ, PIN hội thoại ẩn, trạng thái soạn/nhận/xem theo lựa chọn | Chưa đối chiếu mọi sự kiện thay đổi ẩn hội thoại giữa nhiều thiết bị |
| Khóa ứng dụng | Mã sáu số theo máy, Ctrl+L, tự khóa, đổi hoặc tắt mã | Khóa giao diện, không thay thế bảo vệ tài khoản hay quyền truy cập hệ điều hành |
| Hệ điều hành | Windows x64, Linux x64, SDL2, CPU hoặc GPU tùy chọn | Linux mới được biên dịch chéo ở lượt này. Chưa có đầy đủ khay hệ thống, tự khởi động và thông báo hệ điều hành |
| Giao diện | Logo, biểu tượng, font và tài nguyên lấy từ bộ PC đã có trong dự án, chat native, popup chuyển tiếp nhiều loại, chọn vùng chụp trên desktop ảo và các bảng chức năng | Chưa đạt đối chiếu hình ảnh 100% ở mọi màn hình và kích thước |
| Tài nguyên máy | Đọc SQLite theo trang, ghi theo lô, chọn giới hạn bộ nhớ đệm. Mặc định giữ lịch sử đã tải | Chưa đo lại RAM, CPU hoặc tải 2.000 nhóm trong bản này. Chưa xác nhận mục tiêu dưới 50 MiB |

Các gói phát hành không chứa dữ liệu tài khoản thật. Mọi thao tác viết lên tài khoản chỉ diễn ra khi người dùng sử dụng và xác nhận chức năng trong ứng dụng.
