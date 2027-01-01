# Kiểm tra từng màn hình với Zalo PC

## Nhấp đúp để trả lời và dán bảng

- [Vùng nhấp đúp](../internal/desktop/timeline_double_click_test.go) được kiểm tra trên cửa sổ chính và chat riêng. Vùng trống đối diện bong bóng tin nhắn có thể mở trả lời. Nhấp vào chữ và tên người gửi được xử lý riêng.
- [Dán từ bảng tính](../internal/desktop/paste_excel_test.go) kiểm tra các lựa chọn ảnh, văn bản và hỏi trước khi dán, bao gồm cấu hình do máy chủ trả về. Kiểm thử dùng dữ liệu mô phỏng. Chưa kiểm tra với Excel đang mở.
- [Bản đồ mã nguồn](ARCHITECTURE.md) dẫn tới các gói sau khi tách giao diện. Đã đối chiếu 436 vị trí gọi API, còn 6 vị trí chưa xác định phương thức HTTP. Tìm được đường dẫn trong JS chưa đủ để xác nhận hành vi thực tế.

## Lượt rà ngày 02/01/2027

Đối chiếu Zalo PC 26.12.20 và [core 29b4655](https://github.com/kami2k1/zalo-api/commit/29b4655). [Bản đồ JS](../map.md) có 1.050 mốc trong 202 tệp. Riêng 118 tệp gốc của phiên bản này đã đọc hết 62 tệp, đọc một phần 53 và còn 3 chưa đọc trực tiếp. Đối chiếu SHA-256 của cả 4.373 tệp không thấy sai lệch. Trong 436 vị trí gọi API tĩnh, vẫn còn [6 phương thức HTTP chưa xác nhận](API-CONTRACTS.tsv).

| Chức năng | Đã kiểm tra | Giới hạn |
| --- | --- | --- |
| Cuộn trong hai cửa sổ | Thử ảnh đổi chiều cao 410 xuống 140 px, dòng đang đọc giữ y=670. Chỉ theo tin mới ở khoảng cách nhỏ hơn ngưỡng tài khoản, mặc định 100 px. | Bài thử dùng SDL và ảnh mẫu. Không lấy số đo của trang cũ sau khi chuyển trang hoặc đổi chiều rộng. |
| Thư viện | Kiểm tra 180 ảnh cùng mili giây, trước sửa chỉ có 98 mã. Cả kho và bảng bên phải lấy đủ 101 ảnh qua 50, 50 và 1. Lọc theo mã người gửi, loại tin xóa riêng, thu hồi và hết hạn. | Dữ liệu phân trang mô phỏng. Với 14 ảnh đã gửi trên tài khoản thật, hiện 4 ảnh, 9 ảnh không tìm thấy và 1 lỗi tạm thời. Không thấy ảnh tải thành công mà giao diện bỏ qua trong mẫu này. |
| Cài đặt tin nhắn | Thử bấm đổi và mở thư mục. Kiểm tra hộp chọn Windows bằng COM, hủy, đổi tài khoản, khởi động lại và ổ bị ngắt. Kiểm tra tách trạng thái đang soạn nhận vào và gửi đi. | Chưa chạy hộp thoại trên Linux. Thay đổi nơi tải tệp không di chuyển lịch sử. |
| Cuộc gọi | Kiểm tra tắt camera khi dừng chia sẻ, đổi thiết bị, giữ cuộc gọi, thu nhỏ và gói đang truyền. Mười bài hồi quy chạy 50 lượt. | Nguồn hình tổng hợp, UDP nội bộ và sự kiện SDL. Chưa đo hình, âm thanh ở máy đối phương. |
| OCR | Kiểm tra cờ theo tài khoản, chọn từ trên ảnh xoay, hủy khi chuyển ảnh và bộ nhận dạng Windows thật trên ảnh chữ mẫu. | Không bảo đảm ngôn ngữ chưa cài. Chưa đối chiếu độ chính xác với bộ nhận dạng của Zalo. |

Đã chạy 1.650 bài chính, 75 bài nội bộ và công cụ Go, 25 bài Python và kiểm tra tĩnh cho Windows và Linux. Bộ kiểm tra mặc định bỏ qua 21 bài cần điều kiện riêng.

Tám bài chỉ đọc chạy riêng dùng tài khoản đã đăng nhập, kho cục bộ và cửa sổ SDL riêng. My Documents khớp 28/28 tin gần nhất và 535/535 tin cũ trên 13 trang. Khi cuộn hai chiều, 567 bản ghi tạo 564 dòng cùng 3 bản trùng đã gộp. Tìm được tin nằm ngoài 32 tin đầu tiên. Sáu cửa sổ thử hiển thị được 5 bản xem trước ghim nhưng chưa lấy được tin gốc nào trong mẫu. Hai lượt thử 20 gợi ý sticker có 5–6 bộ phát đang hiển thị và 4–5 vùng thay đổi điểm ảnh. Hai nhóm trùng tên cho hai trạng thái khác nhau, nhóm còn tham gia được thử đến bước hủy. Trạng thái V2 đã lưu báo 1.871 gói, 674.154 tin đã nhập, có xác nhận ghi và ACK. Đây là lần chuyển cũ. Chưa chạy lại một lượt đồng bộ điện thoại mới.

## Lượt rà ngày 01/01/2027

Đối chiếu Zalo PC **26.12.20** với core [8ea1a7a](https://github.com/kami2k1/zalo-api/commit/8ea1a7a89fbce8e6cf88254c3b36c27601791534). [Bản đồ JS](../map.md) có 954 mốc trong 202 tệp. Trong 118 tệp gốc của phiên bản này, đã đọc hết 56, đọc một phần 59 và chưa đọc trực tiếp 3 tệp. Các số liệu bên dưới ghi nhận từng ca kiểm tra tại thời điểm chạy.

| Chức năng | Đã kiểm tra | Giới hạn còn lại |
| --- | --- | --- |
| Bản build Windows | 1.572 bài của ứng dụng, 72 bài nội bộ và 25 bài Python đều đạt. Kiểm tra tĩnh Go trên Windows và Linux. | Bộ mặc định bỏ qua 21 bài cần điều kiện riêng. Tám bài chỉ đọc dùng phiên thật được chạy riêng. |
| [V2 và khoảng thời gian](../internal/desktop/transfer_scope_range_test.go) | Chặn xác nhận khi thiếu khoảng được yêu cầu, kể cả khi nhận các lô trùng nhau. Kiểm tra [mã tin thay đổi](../internal/desktop/sync_v2_indexed_id_test.go), [lọc tin đã xóa](../internal/desktop/archive_suppressed_test.go) và [khởi động lại](../internal/desktop/transfer_document_restart_test.go). | Lượt V2 đã lưu có xác nhận cuối. Không có lượt truyền mới từ điện thoại. Khi máy chủ không khai báo khoảng cần gửi, ứng dụng không thể chứng minh đủ mọi tin. |
| My Documents và [cuộn lịch sử](../internal/desktop/transfer_page_gap_test.go) | Đối chiếu 28 tin gần nhất và 535 tin cũ từ 13 trang. Cuộn hai chiều trong SDL hiển thị 564 mục sau khi gộp ba bản trùng trong 567 tham chiếu cục bộ. | Hai phép kiểm dùng nguồn khác nhau. Không suy ra toàn bộ các hội thoại khác đều đủ dữ liệu. |
| [Tin ghim](../internal/desktop/pinned_notice_test.go) | Mở sáu cửa sổ chat. Cả năm ghim thiếu tin gốc đều mở được nội dung xem trước do bảng ghim cung cấp. | Không có đích gốc nào trong năm ca này để cuộn tới. Đường nhảy tới tin gốc được kiểm tra bằng [kho mẫu](../internal/desktop/pinned_client_jump_test.go). |
| [Tìm trong hội thoại](../internal/desktop/inchat_live_test.go) | Truy vấn qua SDL tìm thấy tin cũ ngoài 32 tin đầu. Kiểm tra [bộ lọc ngày](../internal/desktop/inchat_calendar_test.go) và [cụm từ](../internal/desktop/inchat_match_test.go). | Bài trên tài khoản thật chỉ dùng một cụm từ, không ghi nội dung vào báo cáo. |
| [Rời nhóm](../internal/desktop/group_leave_http_test.go) | Phân biệt các nhóm cùng tên bằng mã nhóm. Nhóm đã rời không mở xác nhận mới. Với nhóm còn là thành viên, mở xác nhận rồi hủy. Lỗi HTTP và phản hồi thiếu mã được kiểm thử bằng máy chủ giả. | Không rời nhóm hay thay đổi thành viên thật. |
| Ảnh và [bản đã lưu](../internal/desktop/photo_saved_tile_test.go) | Cả ba biến thể của một ảnh rộng trả về cùng nguồn 994 × 187. Khung xem đầu tiên dùng đủ số điểm ảnh đó. Trong một bộ 14 ảnh, 4 ảnh hiển thị, 9 ảnh trả HTTP 404 và 1 ảnh trả 502. | Không có bản lưu đúng phạm vi nào khớp bộ 14 ảnh. Không thể phục hồi chi tiết ngoài nguồn hiện có. Kiểm tra [thời hạn ảnh](../internal/desktop/photo_expiry_test.go) bằng dữ liệu mẫu. |
| Gợi ý sticker | Nhận 20 gợi ý, 11 ứng viên có chuyển động, 4 đang phát và 3 có khung hình thay đổi trong lúc quan sát. | Chưa xác minh hết từng sticker. |

### Phạm vi đối chiếu API và nhãn

Trong [bảng lời gọi](API-CONTRACTS.tsv), tìm được cả 426 đường dẫn khác nhau trong 76 tệp JS. Trong 436 vị trí gọi, có 430 vị trí khớp phương thức và sáu vị trí chưa xác định được phương thức. Theo cách nối lệnh Go, có 351 lời gọi trực tiếp, 34 lời gọi qua hàm bọc, 14 trường hợp có thể đi qua interface và 37 trường hợp chưa xác định. Khớp đường dẫn chưa chứng minh đúng tham số, phản hồi hay hành vi trên màn hình.

[Bảng nhãn](UI-LABELS.tsv) đối chiếu 1.387 vị trí và 882 chuỗi khác nhau với 6.436 bản dịch. Có 704 vị trí khớp chính xác, 20 vị trí chỉ khác cách trình bày và 663 vị trí cần xem lại trong ngữ cảnh. Các mục theo ngày trước đây giữ số liệu của lần kiểm tra tương ứng.

## Lượt rà ngày 31/12/2026

Đối chiếu renderer PC **26.12.20** và core [5308b66](https://github.com/kami2k1/zalo-api/commit/5308b6690eeedb9cd7b02896202bb74a1aaba296). Tra [từng file JS](../map.md), [hàm Go tương ứng](JS-GO.md), [lệnh gọi từ ứng dụng](API-CONTRACTS.tsv) và [nhãn trên màn hình](UI-LABELS.tsv) để xem phạm vi đã kiểm.

| Chức năng | Ca đã tái hiện và cách xác minh | Giới hạn |
| --- | --- | --- |
| Kiểm thử đóng gói ngày 31/12 | 1.449 bài đạt, gồm 64 bài ở các gói nội bộ và 1.385 bài của ứng dụng. Bộ công cụ đối chiếu có thêm 24 bài đạt. | 20 bài cần điều kiện riêng được bỏ qua trong lượt mặc định. Các lượt dùng tài khoản thật ở dưới chỉ đọc dữ liệu. |
| Dữ liệu thật | Sáu cửa sổ riêng gồm My Documents, một chat cá nhân và bốn nhóm. Ba cửa sổ có ghim, ba cửa sổ trống. Cuộn hai chiều trong My Documents khớp 564 mục cần hiển thị sau khi đối chiếu dữ liệu và lệnh điều khiển. | Đọc lại trạng thái V2 đã lưu cho thấy đã ghi dữ liệu và nhận xác nhận. Chưa chạy một lượt đồng bộ điện thoại mới trong lần kiểm tra này. |
| Nhóm chung | [Hồ sơ và khung chat](../internal/desktop/profile_extra_test.go) dùng GET 11864. [Lời mời và gợi ý](../internal/desktop/contact_center_related_test.go) lấy theo lô bằng POST 11439, lọc trùng, ẩn nhóm riêng tư, kiểm tra vùng bấm ở ba độ rộng. | Kiểm tra thực tế chỉ đọc thông tin hồ sơ. Thử phản hồi lời mời bằng máy chủ giả. |
| Xóa thành viên | [Thông báo nhóm](../internal/desktop/group_member_pc_test.go) nhận cả remove_member, tên mã nhóm dùng groupId hoặc group_id. Đóng chat nếu tài khoản hiện tại nằm trong danh sách bị gỡ. | Không thực hiện xóa thành viên thật. |
| Ghim và lịch sử nhiều cửa sổ | [Kiểm thử ghim](../internal/desktop/popout_pins_test.go) tách phiên bản theo chat và cập nhật sau nhập. [Kiểm thử phân trang](../internal/desktop/paging_live_gap_test.go) đọc lại phần bị ghi đè khi có tin mới. | [Kiểm tra trực tuyến](../internal/desktop/popout_pins_live_test.go) chỉ cho phép đọc. Không tạo, sửa hay bỏ ghim. |
| Tìm tin, trích dẫn và ghim | [Chọn đúng tin](../internal/desktop/search_jump_identity_test.go) kiểm tra ID chính, ID phụ trùng, kết quả về trễ, chat khác và tin đã bị xóa. | Phạm vi này kiểm đích đến, chưa đánh giá toàn bộ giao diện tìm kiếm. |
| Thẻ tin Zinstant | [Bản tin Sync2](../internal/desktop/zinstant_pc_actions_test.go) giữ nội dung thẻ, lệnh sao chép và điều hướng. Chỉ thao tác khi người dùng bấm được nút tương ứng. | Chưa dựng đầy đủ mẫu động. Các bản tin bị mất dữ liệu trong lượt nhập cũ không thể tự tạo lại nội dung đã mất. |
| Đường dẫn profile | [Kiểm thử di chuyển](../internal/desktop/profile_move_isolation_test.go) dùng thư mục tạm, khóa nguồn, junction NTFS và lỗi ghi cấu hình. | Không đổi thư mục người dùng khi chạy thử. Nếu bước công bố cấu hình cuối cùng lỗi, giữ cả nguồn lẫn bản sao để kiểm tra. |
| F5 sau khi mở lại | [Kho SQLite và máy chủ giả](../internal/desktop/cursor_restart_guard_test.go) đặt bản tạm từ điện thoại lên đầu lịch sử. F5 phải tìm được mốc hợp lệ, lấy hai tin bị thiếu và giữ số chưa đọc. | Chỉ tìm lùi tối đa 16 dòng khi khôi phục mốc. Nếu chưa đủ bằng chứng, bỏ mốc tạm và dùng đường tải ban đầu. |
| Trạng thái đã xem | [V1, V2 và lịch sử đám mây](../internal/desktop/read_status_sources_test.go) kiểm tra riêng cờ đọc của PC và xác nhận từ bên kia. [Hai cửa sổ SDL](../internal/desktop/read_occlusion_test.go) kiểm tra tin bị thanh thông báo che, đổi tiêu điểm và đổi kích thước. | Không tự sửa mọi dấu đã xem cũ khi không còn bằng chứng về nguồn. |
| My Documents | [Lệnh điều khiển](../internal/desktop/document_controls_test.go) và [tệp đính kèm trùng](../internal/desktop/document_view_duplicates_test.go) đi qua các trang hai chiều. Kiểm tra chỉ đọc còn đối chiếu từng mã gốc với mục thực sự được vẽ. | Khi chưa chứng minh được hai bản là một, giữ cả hai. Mỗi lần tìm cặp gần mép trang đọc bổ sung tối đa 64 dòng. |
| Ảnh HD | [Nút HD trên SDL](../internal/desktop/photo_viewer_refresh_hd_test.go) đổi nguồn đã hết hiệu lực, giữ mức phóng to và ảnh đang vẽ khi bị hủy hoặc gặp lỗi. | Cần có nguồn còn dùng được và thuộc đúng tin. Không đảm bảo phục hồi tệp đã hết hạn trên mọi máy chủ. |
| Cửa sổ cuộc gọi nhỏ | [Khung hình màu trên SDL](../internal/desktop/call_sharing_pip_test.go) kiểm tra trường hợp tắt camera nhưng vẫn chia sẻ và trường hợp cuộc gọi khác tái sử dụng số thứ tự khung. | Nguồn mẫu, chưa dùng hai thiết bị thật. |
| Chuyển tiếp và cửa sổ chat | [Vùng tiêu đề của cửa sổ](../internal/desktop/window_caption_cycle_test.go) kiểm tra thao tác đóng hộp chia sẻ, thu nhỏ và khôi phục. | Kiểm tra sự kiện SDL chưa bao phủ mọi thiết lập tỷ lệ màn hình Windows. |
| Rời nhóm | [Chọn quản trị viên ở trang tiếp theo](../internal/desktop/group_leave_pages_test.go) kiểm tra phân trang, lỗi tải và số lần thử lại. | Không rời nhóm trên tài khoản thật trong lượt này. |

Phân tích tĩnh tìm thấy 426 đường dẫn trong 76 file JavaScript. Trong 435 lời gọi có 429 khớp hợp đồng đã nhận diện, 6 chưa xác định được phương thức HTTP. Có 352 nơi gọi trực tiếp, 34 qua hàm trung gian của core, 15 có thể qua interface, 34 cần kiểm tra thêm. Kết quả này không chứng minh từng thao tác đã hoàn tất trên máy chủ.

## Lượt rà ngày 30/12/2026

Xem [bản đồ từng file JS](../map.md), [tra ngược từ Go](JS-GO.md) và [các đoạn đã đọc](JS-EVIDENCE.md). Lượt chạy với core `24c9a5e` tìm thấy cả 426 đường dẫn trong 76 file JS của pc-dist 26.12.20. Trong 435 lời gọi, 429 khớp phương thức và mã lệnh ở mức phân tích tĩnh. Sáu lời gọi còn thiếu bằng chứng về phương thức HTTP. Bảng [API-CONTRACTS.tsv](API-CONTRACTS.tsv) ghi chi tiết từng dòng. Với `/api/znoise`, luồng V1 dùng POST của `getnuid`. GET của `getNoisedUids` thuộc luồng khác.

Trong 435 lời gọi, có 352 nơi gọi trực tiếp từ ứng dụng, 34 qua hàm trung gian của core, 15 có ứng viên qua interface và 34 chưa xác định được nơi gọi bằng phân tích tĩnh. Những con số này chỉ cho biết vị trí tham chiếu trong mã nguồn. Việc xác minh tham số, dữ liệu trả về và hành vi trên màn hình cần bài kiểm tra riêng.

- [Ghim hội thoại](../internal/desktop/conversation_pins_test.go) kiểm tra thứ tự riêng của hai thẻ, cập nhật từ thiết bị khác và khôi phục sau khi mở lại. Ghim hội thoại và ghim tin trong bảng tin nhóm dùng hai danh sách khác nhau.
- [Gợi ý GIF](../internal/desktop/sticker_suggestion_gif_test.go) kiểm tra cả trường hợp không có sticker, giao diện chat chính và cửa sổ tách. Core giữ đúng kiểu của `contentId` khi máy chủ có trả trường này.
- [Thẻ Zinstant V1](../internal/inbox/zinstant_pc_test.go) kiểm tra cách ghép `item`, `pcItem` và `bundle_data`, gồm cả trường hợp `layoutPC` bằng 0. Phạm vi kiểm tra là các trường tĩnh. Mẫu động và chuỗi thao tác của thẻ vẫn cần rà thêm.
- [Phím chụp màn hình](../internal/desktop/screenshot_hotkeys_windows_test.go) kiểm tra đăng ký tổ hợp mới, xung đột, giữ tổ hợp cũ và chuyển yêu cầu về đúng cửa sổ. Bài thử dùng bộ đăng ký phím giả lập và SDL ẩn. Chưa xác minh trên hệ thống có hai màn hình vật lý.

## Lượt rà ngày 28/12/2026

Xem [kiểm tra ảnh, album và cửa sổ chat](MEDIA-REGRESSIONS.md) cho lượt sửa sau với core `7583560`. Các số liệu trong bảng dưới được giữ theo phiên bản đã đo.

Rà soát ngày 28/12/2026 trên Windows. Bản tham chiếu là Zalo PC **26.12.20**, client 700. Kiểm thử với core công khai `fe1618d`, tắt `go.work`. Bảng dưới phân biệt việc tìm thấy một lệnh, kiểm tra luồng bằng dữ liệu mẫu và quan sát trên tài khoản thật.

## Từ màn hình tới máy chủ

| Bằng chứng | Kết quả và giới hạn |
| --- | --- |
| Tên đường dẫn | [426/426 đường dẫn của Go](API-ROUTE-CROSSCHECK.tsv) xuất hiện trong 76 tệp JS. Một số tên chỉ nằm trong bảng khai báo. |
| Phương thức HTTP và mã lệnh | Trong [435 lời gọi thuộc 20 nhóm](API-CONTRACTS.tsv), 429 có bằng chứng khớp cả hai. Sáu trường hợp chỉ xác định được mã lệnh. Không suy ra định dạng tham số hoặc quyền tài khoản từ tên đường dẫn. |
| Nơi gọi trong ứng dụng | 352 lời gọi có điểm tham chiếu trực tiếp, 34 qua hàm trung gian của core, 15 có ứng viên qua interface, 34 chưa nối được tới UI bằng phân tích tĩnh. Mỗi dòng ghi vị trí trong Go và JS. |
| Chiều ngược lại | [41 đường dẫn riêng trong renderer](API-RENDERER-ONLY.tsv) gồm các phiên bản khác của API nhóm, đăng nhập, cập nhật phiên, tệp và hồ sơ. Cần kiểm tra điều kiện sử dụng từng nhánh trước khi kết luận thiếu tính năng. |
| Chữ trên màn hình | [1.367 vị trí với 875 nhãn khác nhau](UI-LABELS.tsv). 685 khớp nguyên văn, 20 khác kiểu chữ hoặc dấu câu, 662 cần xem theo ngữ cảnh. Các câu ghép động, dữ liệu tài khoản và mức độ giống nhau về bố cục không đo được bằng phép so này. |
| Kiểm thử đóng gói | Lượt tích hợp có 890 bài đạt, gồm bài tải lớn bằng SDL, và 9 bài bỏ qua. Lượt kiểm tra riêng sau khi sửa phạm vi tải lại có 86 bài đạt. Hai lượt có bài trùng nhau. |
| Tài khoản thật | Đã kiểm tra trạng thái đăng nhập ở hai ứng dụng. Bản Go đọc được hồ sơ, nhóm, bản xem trước, mốc đã xem và một trang lịch sử nhóm khớp bản xem trước. Từ điển và gợi ý sticker trả dữ liệu. Kiểm tra riêng cấu hình phiên bản 694/700 cho kết quả giống nhau về cờ và thời gian chờ trên tài khoản thử. |
| Giới hạn | Chưa thực hiện xóa, rời nhóm, gửi tin hoặc gọi cho người khác trên tài khoản thật. Cần thiết bị nhận để đánh giá hình ảnh, âm thanh và nhiều màn hình vật lý. |

Sáu phương thức HTTP chưa xác nhận thuộc `/api/cm/pc/dl`, `/api/group/sharefile`, `/api/message/sharefile`, `/api/message/giphy/dicts`, `/api/syncmsg/confirm` và `/api/voicecall/requestaudio2video`. Lệnh chia sẻ tệp `sharefile_full` có đường dẫn và mã riêng. Kết quả đối chiếu của lệnh này không chứng minh cách gọi `sharefile`.

## Ma trận màn hình

| Màn hình hoặc luồng | File chính | API hoặc event chính | Kết quả |
| --- | --- | --- | --- |
| Đăng nhập, phiên và tài khoản | `login.go`, `session.go`, `settings_modal.go`, `account_tools.go`, `desktop.go` | Auth login/session/QR, active devices, password/2FA, profile update, privacy, auto-delete, block sharing | Đã đối chiếu route và test session/auth |
| Danh sách chat, chat detail và hội thoại | `sync.go`, `timeline.go`, `groups.go`, `actions.go`, `archived_chats.go`, `hidden_chats.go` | Conv preload/pin/unread, Message/Group send/edit/delete/quote/react/typing, group status | Đã chạy test cloud cursor, outgoing routes, unread và receipt |
| F5, lịch sử và cloud | `offline_reload.go`, `cloud.go`, `cloud_checkpoint.go`, `background_sync.go` | `/api/cm/*`, `get-last-msgs`, offline checkpoint, range/old/recent paging | Đã chạy test cursor, paging, retry và restart |
| Tìm kiếm, link và chooser | `all_search.go`, `links.go`, `chooser.go` | RangeGetV2, ParseLink/RenewLink/ScanURL, group invite preview/join, board pin chooser | Đã đối chiếu route và test search/link/chooser |
| Soạn tin, forward, sticker và GIF | `attachment.go`, `forward_wire.go`, `gif_picker.go`, `stickers.go`, `message_cards_rich.go` | Message/Group send routes, file upload, forward, sticker/GIF, contact card | Đã chạy outgoing, file, sticker và forward contract tests |
| Media library và viewer | `library.go`, `photo_viewer.go`, `paint.go`, `paste.go` | Media store list/preview/remove, authenticated media fetch, local capture/paste | Đã chạy media store, attachment checksum và crop/viewer tests |
| Danh bạ, bạn bè và hồ sơ | `contact_center.go`, `directory.go`, `profiles.go`, `member_profiles.go`, `sender_profiles.go`, `social.go`, `social_service.go`, `mute.go`, `right_panel.go` | Friend request/block/recommend, profile/avatar, group member hydration, mute, OA | Đã chạy directory, social, profile and member contract tests |
| Nhóm và cộng đồng | `group_admin.go`, `community.go` | Group create/info/member moderation/invite/link/quota/upgrade, blocked and pending members | Đã chạy group admin, community quota and invite tests |
| Cuộc gọi, camera và chia sẻ màn hình | `calls.go`, `call_ui.go`, `call_media_state.go`, `camera.go`, `screen_share_*`, `share_audio_*` | Voicecall 1-1/group, hold/upgrade, share screen, camera and system audio state | Đã chạy call lifecycle, upstream parity, camera and screen-share tests |
| Board, lịch, todo và poll | `shared_board.go`, `account_tasks.go`, `todo_workspace.go`, `polls.go` | Board pin/topic/reminder, todo CRUD/status/ding/verify, poll lifecycle | Đã chạy board/calendar and poll/todo tests |
| Catalog và tiện ích doanh nghiệp | `catalog.go`, `auto_reply.go`, `broadcast.go`, `labels_sync.go` | Product catalog CRUD/photo/card, auto-reply, broadcast, labels | Đã chạy catalog, business and broadcast contract tests |
| Đồng bộ điện thoại V1/V2 | `phone_transfer.go`, `transfer_receive.go`, `transfer_ui.go`, `phone_sync_mode.go` | V1 `/api/message/*` plus syncmsg control, V2 request-sync, WS 590/591/592, ACK/dispose | Mô phỏng nhận gói trễ, đánh thức, từ chối sai phiên, kiểm tra dữ liệu, hủy và khôi phục |
| Router E2EE và wire decoder | `e2ee_router.go`, `sync_v2_proto.go` | E2EE route family, legacy fallback, sync chunk/protobuf decode | Đã chạy E2EE catalog and zproto tests |

## Những khác biệt đã sửa và cách kiểm tra lại

| Thao tác | Hành vi cần giữ | Kiểm thử hoặc mã đối chiếu |
| --- | --- | --- |
| Mở lại, bấm F5, chuyển Ưu tiên và Khác | Tải bù từng vòng, tiếp tục từ mốc đã lưu, tách chấm báo trên thẻ khỏi biên nhận đọc hội thoại | `TestRestartUnreadAndVisibleGroupSeen`, `TestSubtabSearchAndForegroundDoNotClearRows`, `chat_tabs.go` |
| Xem một tin rồi nhận tin mới | Mốc đã xem của tin trước không đánh dấu tin sau. Chỉ gửi biên nhận khi cửa sổ thực sự có tiêu điểm và hiển thị tin cuối. | `TestReadOnlyAfterFocusedPresentation`, `outbound_activity.go`, `internal/inbox` |
| Xóa cuộc trò chuyện | Xác nhận đúng tin cuối, giữ mốc xóa qua lần khởi động và lượt đồng bộ sau. Tin mới hơn vẫn hiển thị. | `TestDeleteConversationThroughConfirmationAndTransport`, `TestDeleteHistorySurvivesRestartAndDelayedPages`, `TestPhoneImportDoesNotRestoreClearedConversation` |
| Rời nhóm, tham gia lại | Chỉ bỏ nhóm sau khi thành công, dọn cả cửa sổ riêng. Bỏ qua sự kiện cũ khi đã vào lại. Kiểm tra quyền tại lúc thực hiện. | `TestGroupLeaveFromPanelAndRestart`, `group_policy.go` |
| Thanh tiêu đề và cửa sổ riêng | Vùng kéo tránh các nút thu nhỏ, phóng to, đóng và khóa. Bấm ô nhập hoặc sticker ở mép trái chỉ tác động cửa sổ riêng. Thanh tiêu đề chat Windows 32 px theo CSS 26.12.20. | `window_caption_test.go`, renderer dòng 135818–135829, 253307–253339, 917043–917136 |
| Cuộn lịch sử | Tính theo pixel, giữ tin đang đọc khi có tin mới, tách con trỏ lịch sử giữa cửa sổ chính và cửa sổ riêng. | `wheel_scroll_test.go`, renderer dòng 22644–22657, 23704–23722 |
| Sticker động | Phát tối đa năm vòng trong dải gợi ý, phát lại khi rê chuột hoặc chọn bằng bàn phím. Ngừng hẹn khung hình khi ẩn. | `sticker_suggestion_motion_test.go`, renderer dòng 31200–31226, 445510–445514, 445556–445568 |
| Gõ nội dung | So cụm từ với từ điển, tôn trọng cấu hình, bỏ kết quả cũ, cuộn gợi ý. Gợi ý thành viên khi nhập @ tách khỏi đề xuất tự động. | `TestStickerSuggestionsRespectAccountTimingAndLimit`, `TestStickerSuggestionNarrowScrollAndSettings`, `TestComposerStickerSuggestionsSDL` |
| Chia sẻ | Hộp chọn người nhận thuộc cửa sổ gửi, lọc người nhận không đủ điều kiện và giới hạn ghi chú theo byte UTF-8. Mở cửa sổ chat riêng là thao tác khác. | `forward_wire.go`, `multiwin_test.go` |
| Tìm kiếm, danh bạ | Tôn trọng PIN của hội thoại ẩn, phân trang lời mời, phân biệt lời mời hết hạn và đang chờ. | `TestContactsPCInvitationPageStatusAndExpiry`, `all_search.go` |
| Kho ảnh và tệp | Phân biệt kho cục bộ và máy chủ, xóa đúng hàng trong kho, không xóa tin nhắn tương ứng. | `TestLibraryServerMediaStoreAPIs`, `library.go` |
| Bình chọn, nhắc hẹn, công việc | Tôn trọng ẩn danh và ẩn kết quả. Không tự bỏ phiếu khi thêm lựa chọn. Kiểm tra lại quyền ghim khi gửi. | `polls.go`, `shared_board.go`, `account_tasks.go` |
| Chụp và gọi | Trả tiêu điểm cho cửa sổ nguồn sau khi chụp, xử lý hủy, phục hồi trạng thái mic khi nhả phím hoặc mất tiêu điểm. | `TestScreenshotPopoutReturnsOnlyToSourceWindow`, `TestScreenshotProtectedWindowsRestoredOnReadFailure`, `calls.go` |
| Gián đoạn khi đang nhập | Kiểm tra thử lại gói V2 thiếu cờ kết thúc, dữ liệu trên đĩa sau khi mở lại, cách lưu khi máy sắp đầy và giao diện khi giao dịch ghi chưa xong. | `transfer_reprepare_test.go`, `transfer_storage_test.go`, `transfer_responsiveness_test.go` |
| Đồng bộ V1, V2 và khôi phục | Ghi riêng kết quả mỗi bản, phân biệt đang chờ với đã tải và đã ghi, thử lại khi gặp lỗi tải tạm thời. | `TestV1PackageRetryMatchesDownloadPhase`, `TestV2BypassSurvivesActivityAndRestart`, `TestPhoneHistorySurvivesProtocolSwitchWithoutLiveSession` |

## Tạo lại bảng đối chiếu

Bản JS tham chiếu và dữ liệu đăng nhập nằm ngoài kho. Các bảng chỉ cần mã nguồn. Chuẩn bị biến `$core` trỏ vào checkout của zalo-api, `$bundle` trỏ vào thư mục pc-dist và `$renderer` trỏ vào bản renderer đã định dạng của cùng phiên bản. Các vị trí dòng trong bảng này dùng Prettier 3.9.10, parser babel và printWidth 120. Đổi bản JS hoặc cách định dạng có thể làm thay đổi số dòng và bằng chứng ghép gián tiếp.

```powershell
$env:GOWORK = 'off'
$startup = (Get-ChildItem -Path "$bundle/lazy/main-startup.*.js" | Select-Object -First 1).FullName
$lang = (Get-ChildItem -Path "$bundle/lazy/lang-vi.*.js" | Select-Object -First 1).FullName
python tools/audit_api.py --core $core --renderer $renderer --startup $startup --bundle $bundle --other-routes docs/API-RENDERER-ONLY.tsv
python tools/audit_ui.py --renderer $renderer --startup $startup --language $lang
```

Xem [trạng thái hội thoại](API-STATE-AUDIT.md) và [đồng bộ, hiệu năng, cuộc gọi](DESKTOP-SYNC-CALL-REVIEW.md) để biết giới hạn của từng phép thử.
