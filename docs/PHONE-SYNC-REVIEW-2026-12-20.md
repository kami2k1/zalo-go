# Phone sync review — 2026-12-20

Phạm vi: đối chiếu luồng ứng dụng đọc được với Go native, lựa chọn V1/V2, cấu trúc request và thứ tự sự kiện. Không gửi đồng bộ thật trong lượt audit này. Kiểm tra cấu trúc request thành công không chứng minh điện thoại đã đóng gói hoặc chuyển được lịch sử.

## 1. Nguồn gọi và lựa chọn phiên bản

Hai phiên bản dùng enum khác nhau. `phoneSyncSource` của Go là mã nguồn gọi nội bộ theo cách đánh số V2; không đưa nguyên số đó vào V1.

| Nguồn gọi | V1 upstream | V2 upstream |
| --- | --- | --- |
| Thủ công | `MANUAL=0` | `MANUAL=11` |
| Cài đặt | `SETTING=4` | `SETTING=6` |
| Đăng nhập lần đầu | `FIRST_TIME_LOGIN=3` | `FIRST_TIME_LOGIN=3` |
| Banner gợi ý | Gọi `sync()` không truyền nguồn, giữ nguồn gợi ý đã lưu | `BANNER_SUGGEST_SYNC=1` |
| Chuyển sau đăng nhập | `TRANSFER_WHEN_LOGIN=10` | `AUTO_SYNC=0` |

Nguồn: [compact-app-pc.pretty.js](PC-REFERENCE.md), dòng 299349–299362 (V1), 359911–359930 (V2), 505163 (banner V1), 523058 (banner V2). Giữ nguồn gốc gợi ý V1 khi áp dụng cờ theo nguồn; source banner V2 không tự biểu diễn nguồn gợi ý V1.

Quy tắc xác minh được:

- V1 bật khi `cross_setting.enable && !cross_setting.offFeature`. Manual, first login và overflow lần lượt có cờ riêng `enableManual`, `enableFirstTimeUse`, `enableOverQueue`; Settings dùng gate chung.
- V2 có gate chung `sync_2_pc.enable`; Settings thêm `enable_on_sync_source_setting`, Auto thêm `auto_sync.enable`. Các nguồn V2 khác dùng gate chung.
- Settings ưu tiên V2 nếu gate nguồn Settings bật; nếu không thì dùng V1 nếu V1 bật. Không có bằng chứng về tự đổi sang V1 sau một lần V2 thất bại.
- Mặc định upstream: V2 global tắt, Settings/Auto source bật; V1 `offFeature=false`, các source gate nói trên bật, nhưng không có giá trị mặc định bật global V1. Thiếu global flag phải được phân biệt với server trả về `false`.
- Remote-config V2 đọc `setttings.features` trước `settings.features` — cách viết ba chữ `t` là có thật. Legacy còn hỗ trợ `settings.cross_setting`.

Mã hiện tại: [phone_sync_mode.go](../internal/desktop/phone_sync_mode.go), `configuredPhoneTransferMode`/`ResolvePhoneTransferMode`; core [phone_sync_config.go](https://github.com/kami2k1/zalo-api/blob/main/client/phone_sync_config.go), dòng 19, 36, 56. Settings gọi source riêng tại [settings_modal.go](../internal/desktop/settings_modal.go), khoảng dòng 2766. Upstream Settings: pretty dòng 351783–351840; nguồn config: dòng 35099–35117, 334824–334829, 579222–579241. Các gate controller nằm trong block `isEnableBySrc` và `Yhe.isFeatureEnabledBySyncSource` của `main-startup.e7df64fe0566d4b30368.js:1`.

Probe chỉ đọc do parent thực hiện đã thấy cả hai global flag có mặt: legacy bật, offFeature tắt, Manual/FirstLogin bật; V2 bật, Settings/Auto bật; cả hai trường `EnabledSet=true`. Đây là kết quả tại thời điểm probe, không phải mặc định cố định cho mọi phiên.

## 2. Request V2 thủ công: cấu trúc khớp

Đối chiếu tĩnh không tìm thấy lỗi bọc JSON hai lần hoặc nhầm tên trường trong đường gọi hiện tại:

- Gửi WebSocket command `590` trước; `592` dùng đánh thức điện thoại đang idle sau khi có phiên.
- Trường request dùng `syncId`, `syncType`, `ek`, `ik`, `toDevice`, `tempKey`, `deviceName`, `req`, `ver`, `ussidx`. Chỉ đối chiếu tên và kiểu trường, không phân tích nội dung mật mã.
- `req.type` là `conversation` hoặc `message`; partition nằm trong `req.queries[]` cùng `from`, `to`, `limit`. Không có trường V2 top-level `source`, `isRetry`, `db_type` hay `partitions` trong đường gọi đã kiểm tra.
- Wire `syncType=0` và `ussidx` bắt đầu từ 0 khớp upstream. Chỉ số tăng ở các request tiếp theo.
- Adapter bỏ lớp `data` đầu vào, core bọc lại đúng một lần; `requestSocketSub` thêm `reqId` cùng cấp với `data`. Đường này không dùng HTTP request-sync cũ.

Bằng chứng Go: [phone_transfer.go](../internal/desktop/phone_transfer.go), `RequestTransferSyncV2` khoảng dòng 1247 và `requestSyncV2Session` khoảng dòng 4539; [service_cloud.go](https://github.com/kami2k1/zalo-api/blob/main/client/service_cloud.go), dòng 779, 822, 903; [socket_requests.go](https://github.com/kami2k1/zalo-api/blob/main/client/socket_requests.go), dòng 181–225. Upstream: pretty dòng 711031–711042; `shared-worker.f32c58b63b6f4273a8a4.js:1`, các block `requestSync`, `nextIndex`, `createConversationDatabase`/`createMessageDatabase`; `main-startup...js:1`, block `RequestSyncToServerHandler`.

## 3. Sau đăng nhập: còn thiếu tích hợp

Upstream lọc `transfer_msg/transfer_after_login` theo thiết bị, chọn sự kiện mới nhất trong batch và bỏ sự kiện quá 10 phút. Sau đó:

- V1 giữ hint tạm thời, vào `run.auto_backup`, chờ tín hiệu thiếu tin hoặc timeout kiểm tra; có thể bỏ lượt chuyển khi xác định không thiếu tin. Khi cần mới gọi request chuyển từ điện thoại.
- V2 giữ hint và chờ `MESSAGE_READY`/`MESSAGE_NOT_READY`. Đủ lịch sử thì bỏ qua; thiếu thì chờ migration hoàn tất nếu cần và khởi chạy Auto.

Go hiện chưa hoàn chỉnh phần này: [phone_transfer.go](../internal/desktop/phone_transfer.go), `HandleControlEvent` khoảng dòng 2745 chưa có nhánh xử lý hint này; `startBackgroundPhoneTransferFrom` khoảng dòng 2130 chỉ truyền mode vào options. Chưa tìm thấy dịch vụ readiness tổng hợp tương đương để quyết định nhận hoặc bỏ lượt chuyển. **Không tự khởi chạy mọi hint khi chưa có quyết định readiness.**

Bằng chứng upstream: pretty dòng 27834–27838, 299474, 577119–577124; các block `handleTransferAfterLoginCtrlEvents`, `validateTransferWhenLoginEvents`, `processTransferWhenLogin`, `checkAndTriggerAutoSync`, `triggerAutoSyncAfterMigrate` trong `main-startup...js:1`.

## 4. Tải preview khác với điện thoại đóng gói lịch sử

[profiles.go](../internal/desktop/profiles.go), dòng 255–269 gọi `GetLastMsgs` để cập nhật preview gần nhất; [sync.go](../internal/desktop/sync.go), dòng 1812 và 2410 theo dõi kết quả lượt tải đó. Thành công chỉ chứng minh tải preview, không chứng minh lịch sử cá nhân/nhóm đã đủ hoặc điện thoại đã nhận yêu cầu đóng gói. Tương tự, [background_sync.go](../internal/desktop/background_sync.go), `tickBackground` khoảng dòng 432 phản ánh tiến độ tải nhóm qua cloud, không phải readiness của phone sync.

## 5. Lỗi đã tái hiện và sửa

- **Backup chặn yêu cầu điện thoại:** cả V1 và V2 chờ `GetBackupMsgInfo` trả về trước khi gửi yêu cầu. Bắt lỗi trả về là nonfatal vẫn không giúp khi API chưa trả về. Đã bỏ truy vấn này khỏi hai luồng phone sync; PC backup restore giữ nguyên. Test transport cố ý chặn API backup đã lỗi trước sửa, qua sau sửa: [phone_sync_bootstrap_test.go](../internal/desktop/phone_sync_bootstrap_test.go).
- **Sự kiện của lượt cũ tác động lượt mới:** kiểm tra danh tính rồi nhả khóa trước khi chọn queue tạo khoảng trống khi thay phiên. Đã kiểm tra và enqueue dưới cùng khóa, loại control sai phiên/thiết bị/trạng thái. Queue đầy trả lỗi rõ ràng cho đúng lượt: [sync_v1_controls_test.go](../internal/desktop/sync_v1_controls_test.go).
- **Mất refresh nhóm chưa mở:** reconnect/invalidation trong lúc `GetLastMsgs` đang chạy bị bỏ qua. Đã giữ tối đa một lượt chờ, tôn trọng cooldown 3 giây, không retry vô hạn do lỗi: [preview_refresh_reconnect_test.go](../internal/desktop/preview_refresh_reconnect_test.go). Hai test đỏ trước sửa, xanh sau sửa; lặp 10 lần đều qua.
- **Bỏ sót OA và tên archive:** thêm `pageMsgs` vào preload; restore tên còn thiếu mà không ghi đè preview mới hơn. Không đồng nhất lỗi OA với lỗi nhóm thường.
- **Trạng thái giao diện:** hiện pha và số gói/tin thực nhận, chặn bấm trùng, giữ tiến trình khi đóng sheet, giữ ACK chưa hoàn tất. Retry giữ nguồn gọi và chọn lại giao thức theo cấu hình. Không tạo phần trăm giả.

## 6. Xác nhận cuối

| Hạng mục | Trạng thái / bằng chứng |
| --- | --- |
| Test core và app sau tích hợp cuối | App SDL Windows: **671 PASS, 0 FAIL, 4 SKIP**; core `go test ./... -count=1` qua; app internal tests qua; core vet và app vet Windows/Linux qua. Log app: `dist/review-loop/final-app-suite.txt`. Live feature probe chạy riêng cũng qua; không yêu cầu transfer. |
| Build và phiên bản chạy thực tế | EXE chính `dist/windows/ZaloGo.exe` đã thay bằng **native-20261220T010831Z**, code commit **e8e4e59**; `--version` trên chính đường dẫn này đã xác nhận. Windows ZIP/Linux tar đã đóng gói và kiểm tra integrity. Cửa sổ mở từ trước chưa thoát nên **chưa xác nhận tiến trình GUI chạy bản mới**; cần Ctrl+Q rồi mở lại. EXE trước được giữ ở `dist/review-loop/ZaloGo-previous-54a0dfc1.exe`. |
| Thiết bị nhận request, đóng gói và chuyển dữ liệu | **Chưa xác minh trên điện thoại thật.** Mock kiểm tra đường gửi yêu cầu không chứng minh đóng gói thành công. |
| Preview tự tải khi chưa mở nhóm | Đã chứng minh với HTTP mock + store thật cho reconnect trong lượt tải; chưa xác minh lại trên tài khoản thật sau thay EXE. |
| Hint sau đăng nhập và quyết định readiness | **Chưa hoàn chỉnh** |

Các số dòng là mốc tại thời điểm audit; dùng thêm tên hàm khi mã đang được cập nhật. Tài liệu không chứa định danh tài khoản, cookie, giá trị hint hoặc payload thật.

Checkpoint: core `d510e68`; camera `ce70763`; phone sync/preview `e8e4e59`. Camera OFF khi khởi tạo session và incoming group đã có regression offline/local UDP; chưa kiểm tra lại với người nhận thật. Linux mới được cross-build/vet, chưa xác nhận runtime Linux.
