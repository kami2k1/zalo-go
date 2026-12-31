# Đối chiếu từng đoạn JS với Go

Tra theo [file JS](../map.md) hoặc [hợp đồng API](API-CONTRACTS.tsv). Đường dẫn JS tính từ thư mục chứa hai thư mục study và upstream. Số dòng bắt đầu từ 1. Dấu @ chỉ vị trí ký tự tính từ 0 trong file nén đã đọc theo UTF-8.

Mỗi dòng ghi một hành vi đã kiểm tra trong mã nguồn. Cột test chỉ tới mã kiểm thử liên quan. Cần xem nhật ký chạy riêng để biết kết quả. Dấu — nghĩa là chưa có đối chiếu ở cột đó.

## `study/main/compact-app/1pet.js`

File gốc `upstream/main-dist/compact-app.js`.

**Đã đọc hết JS** · 104 dòng khai báo hằng số, loại tệp, bộ lọc, loại đề xuất, mục hướng dẫn khi chia sẻ và tạo nhóm. Các thao tác tương ứng được thực thi ở module khác.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-27"></a>`70` | Chia sẻ · chú thích và lọc theo phân loại | [forward_dialog_ui.go:159](../forward_dialog_ui.go#L159) `forwardDialog.draw`, [forward_dialog_ui.go:236](../forward_dialog_ui.go#L236) `forwardDialog.draw` | — | [forward_dialog_test.go:307](../forward_dialog_test.go#L307) `TestForwardDialogPhotoVideoCaptionAndOutbox`, [forward_dialog_test.go:146](../forward_dialog_test.go#L146) `TestForwardDialogTabsLabelsIdentityAndInput` | Module cũ khai báo vị trí hướng dẫn cho công tắc chú thích và bộ lọc phân loại. Các mốc Go chỉ đối chiếu hai điều khiển, chưa xác nhận chính sách hiện hướng dẫn. |

## `study/main/compact-app/3dTn.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-2"></a>`208` | Đặt cửa sổ chat rời nối tiếp | [popout_chat.go:20](../popout_chat.go#L20) `popoutCascadeStepX`, [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | Bước xếp lệch 18 theo ngang và 32 theo dọc có trong cả hai. |
| <a id="media-127"></a>`291` | Tạo cửa sổ xem ảnh riêng | [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow`, [multiwin.go:1843](../multiwin.go#L1843) `handlePhotoSubWindowEvent` | — | [multiwin_test.go:971](../multiwin_test.go#L971) `TestMultiWinNestedClosePhotoAndCallNoStateResurrection` | JS phân biệt cửa sổ ảnh theo URL, Go tạo cửa sổ SDL và xử lý sự kiện tương ứng. |
| <a id="desktop-3"></a>`550` | Ẩn các cửa sổ con đang hiện | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture`, [multiwin.go:490](../multiwin.go#L490) `sdlSubWindow.hide` | — | [desktop_media_regression_test.go:19](../desktop_media_regression_test.go#L19) `TestCaptureWithoutZaloHidesVisibleWindowsOnly` | JS ghi nhớ trạng thái phóng to và toàn màn hình. Go lưu các cửa sổ cần hiện lại. |
| <a id="desktop-4"></a>`578` | Phục hồi cửa sổ chính từ cửa sổ phụ | [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Điểm chung là kiểm tra thu nhỏ trước khi hiển thị. |

## `study/main/compact-app/3t1t.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-5"></a>`58` | Giới hạn kích thước MediaViewer v2 | [multiwin.go:46](../multiwin.go#L46) `ptvWinMinW`, [multiwin.go:1701](../multiwin.go#L1701) `ensurePhotoSubWindow` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Bình thường tối thiểu 760×480, tối đa lúc mở mới 1920×1080. Go giới hạn thêm theo vùng làm việc khi màn nhỏ. |
| <a id="media-130"></a>`58` | Giới hạn kích thước trình xem | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds` | — | — | JS định nghĩa tỉ lệ 16 trên 9, tối thiểu 760 × 480, tối đa 1920 × 1080. |
| <a id="desktop-6"></a>`77` | Căn giữa cửa sổ ảnh trên màn hình | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [runtime_perf.go:889](../runtime_perf.go#L889) `displayUsableBoundsForOpener` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Tính khung trong hệ tọa độ cửa sổ mở ảnh, kể cả màn hình ở bên trái màn hình chính. |
| <a id="desktop-7"></a>`85` | Tính kích thước ban đầu và khôi phục khung ảnh | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [multiwin.go:1666](../multiwin.go#L1666) `computePTVInitialBounds` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Mở lần đầu theo 80% chiều rộng và tỷ lệ 16:9. Khung lưu được giới hạn theo vùng làm việc. |

## `study/main/compact-app/8KBr.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-128"></a>`116` | Lưu vị trí và kích thước trình xem ảnh | [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub`, [multiwin.go:1596](../multiwin.go#L1596) `savePTVWindowBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go lưu giới hạn vị trí sau khi thay đổi cửa sổ. Test chung về lưu giới hạn. |
| <a id="media-129"></a>`191` | Khôi phục vị trí trình xem ảnh | [multiwin.go:1576](../multiwin.go#L1576) `loadPTVWindowBounds`, [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go tính lại kích thước theo màn hình đang mở. |

## `study/main/compact-app/9iYi.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-131"></a>`61` | Không tự thoát khi trình xem ảnh hiện | [photo_viewer.go:337](../photo_viewer.go#L337) `photoViewerDetached` | — | — | Chưa xác nhận điều kiện giữ tiến trình Go khi ẩn cửa sổ chính. |
| <a id="desktop-8"></a>`219` | Hẹn giờ cập nhật lúc cửa sổ thu nhỏ | — | — | — | JS bắt đầu đếm ngược sau khi thu nhỏ và dừng khi phục hồi. Chưa thấy cơ chế cùng mục đích trong Go. |

## `study/main/compact-app/A3j4.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-9"></a>`3` | Lệnh điều khiển cửa sổ | [desktop.go:765](../desktop.go#L765) `sdlWindowHost.Minimize`, [events.go:1004](../events.go#L1004) `maximize`, [multiwin.go:529](../multiwin.go#L529) `sdlSubWindow.minimize`, [multiwin.go:568](../multiwin.go#L568) `sdlSubWindow.toggleMaximize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS khai báo kênh IPC. Go xử lý nút trong sự kiện SDL. |

## `study/main/compact-app/A6RG.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-10"></a>`222` | Thu nhỏ cửa sổ ứng dụng rút gọn | [desktop.go:765](../desktop.go#L765) `sdlWindowHost.Minimize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI` | Mới đối chiếu hành vi thu nhỏ với cửa sổ chính của Go. |
| <a id="desktop-11"></a>`1528` | Đóng cửa sổ ứng dụng rút gọn | [desktop.go:1262](../desktop.go#L1262) `desktopManager.handleCloseRequest` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Nhánh giữ cửa sổ lại trong module JS này chỉ chạy trên macOS. |
| <a id="desktop-12"></a>`1546` | Định danh ứng dụng rút gọn Windows | [tray_windows.go:44](../tray_windows.go#L44) `init` | — | [taskbar_identity_windows_test.go:12](../taskbar_identity_windows_test.go#L12) `TestWindowsTaskbarIdentity` | Go dùng định danh ứng dụng riêng. |

## `study/main/compact-app/BO5E.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-144"></a>`25` | Loại tác vụ sao chép ảnh | [photo_session.go:55](../photo_session.go#L55) `downloadMediaFile` | — | [photo_session_test.go:37](../photo_session_test.go#L37) `TestPhotoSavedSessionDownloadReuseAndIsolation` | Bản compact định danh PhotoCopy riêng, chưa có kiểm thử sao chép tương đương. |

## `study/main/compact-app/F58p.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-136"></a>`333` | Gửi ảnh chụp cho chính mình | [screenshot_actions.go:135](../screenshot_actions.go#L135) `chatCrop.sendScreenshotToMe`, [attachment.go:293](../attachment.go#L293) `sendAttachment` | [service_file.go:369](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L369) `FileService.SendPhotoDirect` | [screenshot_actions_test.go:167](../screenshot_actions_test.go#L167) `TestScreenshotSendToMeUsesItsOwnDestinationAndGate` | Dùng đích cá nhân, tách khỏi cuộc trò chuyện đang chọn. |
| <a id="media-137"></a>`359` | Chuyển tiếp vùng chụp | [crop.go:691](../crop.go#L691) `chatCrop.forwardScreenshot` | — | [forward_dialog_test.go:388](../forward_dialog_test.go#L388) `TestForwardScreenshotSendsSelectionOnlyAfterConfirmation` | Mở hộp chọn người nhận trước khi gửi. |

## `study/main/compact-app/FEqq.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-13"></a>`12` | Thu nhỏ đúng cửa sổ | [desktop.go:765](../desktop.go#L765) `sdlWindowHost.Minimize`, [multiwin.go:529](../multiwin.go#L529) `sdlSubWindow.minimize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | Go dùng lệnh thu nhỏ riêng cho cửa sổ chính và phụ. |
| <a id="desktop-14"></a>`20` | Đổi giữa phóng to và phục hồi | [events.go:1004](../events.go#L1004) `maximize`, [multiwin.go:568](../multiwin.go#L568) `sdlSubWindow.toggleMaximize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS cho phép đặt trạng thái cụ thể hoặc đảo trạng thái. |
| <a id="desktop-15"></a>`61` | Toàn màn hình cấp hệ điều hành | — | — | — | Chưa thấy lệnh tương ứng cho cửa sổ chính trong SDL. Phóng to cửa sổ là thao tác khác. |
| <a id="desktop-16"></a>`72` | Nháy biểu tượng thanh tác vụ | [desktop.go:788](../desktop.go#L788) `sdlWindowHost.Flash`, [desktop.go:1127](../desktop.go#L1127) `desktopManager.syncUnreadBadge` | — | [desktop_test.go:475](../desktop_test.go#L475) `TestTrayUnreadBadgeFlashAndPrivacy` | Go dùng hàm nháy cửa sổ SDL. |
| <a id="desktop-17"></a>`147` | Bảo vệ nội dung khi chụp màn hình | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture` | — | [screenshot_actions_test.go:234](../screenshot_actions_test.go#L234) `TestScreenshotProtectedWindowsRestoredOnReadFailure` | JS đặt bảo vệ cấp cửa sổ. Go ẩn cửa sổ khi tự chụp, chưa thấy phần ngăn ứng dụng khác chụp trên Windows. |
| <a id="desktop-18"></a>`947` | Thoát ứng dụng | [desktop.go:1338](../desktop.go#L1338) `desktopManager.quitFromTray`, [desktop.go:807](../desktop.go#L807) `sdlWindowHost.RequestQuit` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Go gửi yêu cầu thoát qua hàng đợi SDL. |
| <a id="media-138"></a>`1872` | Nhận lệnh chụp kèm hội thoại nguồn | [screenshot_actions.go:23](../screenshot_actions.go#L23) `newScreenshotOrigin`, [crop.go:163](../crop.go#L163) `startScreenshot` | — | [screenshot_actions_test.go:279](../screenshot_actions_test.go#L279) `TestScreenshotPopoutReturnsOnlyToSourceWindow` | JS truyền mã hội thoại qua IPC. Go chụp lại ngữ cảnh tại lúc mở. |
| <a id="media-139"></a>`1878` | Đọc ảnh từ clipboard | [paste.go:57](../paste.go#L57) `readClipboardImages`, [paste_windows.go:39](../paste_windows.go#L39) `clipboardMedia` | — | [paste_test.go:208](../paste_test.go#L208) `TestPasteClipboardImagePNGAndDIBLifecycle` | JS kiểm tra đường dẫn từ clipboard, Go có đường đọc PNG và DIB. |
| <a id="desktop-19"></a>`3863` | Kiểm tra khả năng hiển thị thông báo | [notif_popup_windows.go:784](../notif_popup_windows.go#L784) `newNativePopupDriver`, [desktop.go:2026](../desktop.go#L2026) `execNotifyDriver.Show` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Go chọn bộ hiển thị theo hệ điều hành. |

## `study/main/compact-app/Hfa6.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-20"></a>`9` | Quản lý các cửa sổ phụ theo ID | [multiwin.go:263](../multiwin.go#L263) `registerSubWindow`, [multiwin.go:307](../multiwin.go#L307) `subWindowByID`, [multiwin.go:451](../multiwin.go#L451) `sdlSubWindow.close`, [multiwin.go:1033](../multiwin.go#L1033) `destroySubWindow` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | JS đóng đối tượng cũ khi đặt lại cùng ID. Go quản lý riêng ID SDL và hội thoại. |
| <a id="desktop-21"></a>`50` | Đưa cửa sổ ảnh có sẵn ra trước | [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow`, [multiwin.go:501](../multiwin.go#L501) `sdlSubWindow.raise` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak` | Hiển thị lại và lấy tiêu điểm. Go phục hồi trước nếu đã thu nhỏ. |
| <a id="desktop-22"></a>`146` | Lưu kích thước và vị trí popup | [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub`, [runtime_perf.go:955](../runtime_perf.go#L955) `scheduleWindowBoundsSave` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Đã thấy lưu khung chính và ảnh trong Go. Chưa xác nhận mọi loại popup. |
| <a id="desktop-23"></a>`179` | Áp dụng ngưỡng tối thiểu của MediaViewer v2 | [multiwin.go:46](../multiwin.go#L46) `ptvWinMinW`, [multiwin.go:1701](../multiwin.go#L1701) `ensurePhotoSubWindow` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Tùy chọn cửa sổ v2 lấy giới hạn từ hằng số trong 3t1t.js. |

## `study/main/compact-app/IeyM.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-24"></a>`3` | Chọn cửa sổ nhận lệnh | [multiwin.go:307](../multiwin.go#L307) `subWindowByID`, [multiwin.go:413](../multiwin.go#L413) `windowPtrByID`, [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent` | — | [multiwin_test.go:125](../multiwin_test.go#L125) `TestMultiWinEventWindowIDOffsets`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS tra ID rồi mới dùng bên gửi. Go phân luồng theo ID cửa sổ SDL. |

## `study/main/compact-app/IpiK.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-29"></a>`39` | Kho tin cũ · tách người đã nhận và đã xem | [outbound_activity.go:921](../outbound_activity.go#L921) `network.threadReceiptStatus`, [outbound_activity.go:944](../outbound_activity.go#L944) `network.threadWatermarkSeenPeers` | — | — | Lược đồ MsgInfo trong JS có danh sách tài khoản riêng cho trạng thái nhận và đọc. Các hàm Go đối chiếu trạng thái khi hiển thị, không chứng minh cấu trúc lưu giống nhau. |
| <a id="continuity-30"></a>`523` | Kho tin cũ · mốc chưa đọc theo người dùng | [internal/inbox/checkpoint.go:23](../internal/inbox/checkpoint.go#L23) `Store.checkpoint`, [internal/inbox/checkpoint.go:74](../internal/inbox/checkpoint.go#L74) `Store.SeedUnread` | — | [internal/inbox/replay_test.go:82](../internal/inbox/replay_test.go#L82) `TestRestoreUnreadIsIdempotentAcrossDirectoryReloads` | Bảng unreadInfo có userId, mId và thời gian. Chuyển loại mã tin được khai báo cho SQLite và IndexedDB. Go giữ mốc trong bản ghi dành riêng cho mỗi hội thoại. |

## `study/main/compact-app/Kn1R.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-143"></a>`114` | Sáu hàng đợi tải dữ liệu | [message_cards.go:3856](../message_cards.go#L3856) `startFileCardDownloadFor`, [photo_preview_cache.go:58](../photo_preview_cache.go#L58) `avatarCache.prioritizeVisiblePreviews` | — | [photo_preview_quality_test.go:31](../photo_preview_quality_test.go#L31) `TestPhotoFastScrollPrioritizesCurrentViewport` | Go có ưu tiên theo khung nhìn. Chưa thấy đủ sáu hàng đợi gồm tải tay, tự tải và đồng bộ. |

## `study/main/compact-app/NPVW.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-26"></a>`3` | Chọn màn hình đặt cửa sổ | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [runtime_perf.go:821](../runtime_perf.go#L821) `clampWindowBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Hàm JS chọn màn hình gần con trỏ. Trình xem ảnh Go chọn theo cửa sổ mở ảnh. |
| <a id="desktop-27"></a>`9` | Kiểm tra khung cửa sổ trong vùng làm việc | [runtime_perf.go:821](../runtime_perf.go#L821) `clampWindowBounds`, [multiwin.go:1666](../multiwin.go#L1666) `computePTVInitialBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go giới hạn lại khung đã lưu theo màn hình hiện tại. |

## `study/main/compact-app/XDOQ.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-31"></a>`12` | Theo dõi cửa sổ đang hiện và có tiêu điểm | [events.go:946](../events.go#L946) `mainChatExposed`, [events.go:964](../events.go#L964) `windowActiveForSeen`, [runtime_perf.go:518](../runtime_perf.go#L518) `shouldRenderFrame` | — | [multiwin_test.go:595](../multiwin_test.go#L595) `TestMultiWinIdleDeadlineZeroCPUAndMinimizedMainSubWake`, [perf_p3_test.go:243](../perf_p3_test.go#L243) `TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing` | Đối chiếu các trạng thái ẩn, thu nhỏ và mất tiêu điểm. |

## `study/main/compact-app/ZQzv.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-32"></a>`590` | Hoãn ghi vị trí cửa sổ sau khi thay đổi kích thước | [runtime_perf.go:955](../runtime_perf.go#L955) `scheduleWindowBoundsSave`, [runtime_perf.go:991](../runtime_perf.go#L991) `flushWindowBoundsIfDue` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | JS bỏ qua cửa sổ ẩn hoặc thu nhỏ và lưu cả thông tin màn hình. |
| <a id="desktop-33"></a>`803` | Tạm đưa cửa sổ lên trên | [desktop.go:776](../desktop.go#L776) `sdlWindowHost.PulseOnTop` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Go bật rồi tắt trạng thái luôn ở trên khi đưa ứng dụng ra trước. |

## `study/main/compact-app/j6F3.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-140"></a>`452` | Đăng ký phím tắt toàn hệ thống | [events.go:3388](../events.go#L3388) `matchConfiguredHotkey` | — | — | Bản gốc đăng ký globalShortcut và xử lý phím đã có chủ. Go mới nhận phím SDL khi ứng dụng nhận sự kiện. |
| <a id="desktop-25"></a>`2006` | Menu khay hệ thống | [desktop.go:990](../desktop.go#L990) `desktopManager.buildTrayMenu`, [tray_windows.go:263](../tray_windows.go#L263) `winShellHost.showTrayContextMenu` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Khi đã đăng nhập, JS có mục đổi trạng thái online hoặc bận. Menu Go thiếu mục này và có thêm thao tác ẩn. |

## `study/main/compact-app/j6Qk.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-133"></a>`126` | Thay đổi màn hình trong công cụ chụp | [crop.go:122](../crop.go#L122) `captureDesktopScreen`, [crop_capture_windows.go:40](../crop_capture_windows.go#L40) `desktopCaptureBounds` | — | [screenshot_actions_test.go:214](../screenshot_actions_test.go#L214) `TestScreenshotUnevenDisplaysAndCoalescedRelease` | JS phản ứng khi thêm, gỡ hoặc đổi thông số màn hình. Test Go kiểm nhiều màn hình, chưa kiểm rút cáp lúc đang chụp. |

## `study/main/compact-app/kn3K.js`

File gốc `upstream/main-dist/compact-app.js`.

**Đã đọc hết JS** · 19 dòng đọc thời gian điều hướng Web Vitals. Module chỉ dùng cho môi trường web, không liên quan tới chuyển tiếp tin nhắn.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-28"></a>`5` | Thư viện web · thời gian tải trang | — | — | — | back_forward là điều hướng lịch sử trang trong Web Vitals. Không dùng để gửi tiếp tin hay xử lý nút Chia sẻ. |

## `study/main/compact-app/oRsZ.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-141"></a>`3060` | Lưu thông tin và khung hình sticker | [stickers.go:3175](../stickers.go#L3175) `hydrateStickerMeta`, [stickers.go:1542](../stickers.go#L1542) `newStickerSpritePlayer` | [service_sticker.go:101](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L101) `StickerService.GetDetail` | [emoji_sticker_test.go:284](../emoji_sticker_test.go#L284) `TestStickerParseAndMetadataPreservation`, [internal/inbox/r3_inbox_test.go:118](../internal/inbox/r3_inbox_test.go#L118) `TestR3InboxStickerAnimationMetadataPreserved` | Go có thông tin ảnh động. Cần đối chiếu độ bền dữ liệu qua lần mở tiếp theo. |
| <a id="media-142"></a>`3186` | Lưu lịch sử dùng sticker | [stickers.go:4216](../stickers.go#L4216) `recordRecentSticker`, [stickers.go:4198](../stickers.go#L4198) `recentStickersForAccount` | — | — | JS có bảng theo thời điểm. Go ghi danh sách gần đây theo tài khoản. |

## `study/main/compact-app/pRPw.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-29"></a>`156` | Khởi động lại ngầm khi cửa sổ ẩn | — | — | — | JS kiểm tra trạng thái ẩn hoặc thu nhỏ trước khi khởi động lại. Chưa ghép được đường tương đương trong Go. |
| <a id="media-132"></a>`274` | Trì hoãn tự khởi động lại khi đang xem ảnh | — | — | — | Chưa thấy bộ tự khởi động lại do nhàn rỗi tương ứng ở Go. |

## `study/main/compact-app/pRxM.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-31"></a>`184` | Cảm xúc · mã sự kiện tách khỏi mã tin gốc | [reaction_activity.go:39](../reaction_activity.go#L39) `network.listenReactionActivity`, [reaction_activity.go:124](../reaction_activity.go#L124) `network.drainReactions` | — | [reaction_activity_test.go:14](../reaction_activity_test.go#L14) `TestVisibleReactionReceiptIsNotAnOrdinarySeen`, [reaction_activity_test.go:108](../reaction_activity_test.go#L108) `TestPreviewReactionClearCannotClearUnreadMessages` | Bảng unread_react có mã hội thoại, mã tin và mã sự kiện riêng. Go xử lý xác nhận cảm xúc độc lập. Đoạn này chưa xác minh khôi phục sau khi khởi động lại. |

## `study/main/compact-app/pnQV.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-28"></a>`13` | Ghi nhận sự kiện trạng thái cửa sổ | — | — | — | Cấu hình JS theo dõi cả treo và hồi đáp. Chưa tìm thấy bộ ghi tương đương trong Go. |

## `study/main/compact-app/sF7.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-30"></a>`53` | Đo thời gian cửa sổ bị thu nhỏ | — | — | — | JS đo khoảng rảnh đến khi lấy lại tiêu điểm. Chưa ghép với bộ đo tương đương trong Go. |

## `study/main/compact-app/tjgS.js`

File gốc `upstream/main-dist/compact-app.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-32"></a>`226` | Đóng kho dữ liệu khi có cửa sổ kết nối muộn | [archive.go:1202](../archive.go#L1202) `archive.close` | — | — | PC chuyển tín hiệu đóng cơ sở dữ liệu sang cửa sổ mới kết nối trong khi đang đóng. Các cửa sổ SDL dùng chung kho trong tiến trình nên không có giao thức IPC tương ứng. |

## `study/main/main/1IRP.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-34"></a>`91` | Cửa sổ theo dõi CPU và RAM | — | — | — | JS cộng mức sử dụng của tiến trình rồi hiển thị bảng theo dõi. Chưa xác định màn hình Go tương đương. |

## `study/main/main/3Q1S.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-126"></a>`18` | Lưu ổ đĩa tài nguyên | [profile_data.go:330](../profile_data.go#L330) `updateProfileRegistry`, [profile_data.go:627](../profile_data.go#L627) `saveProfileDataDir` | — | [profile_migration_test.go:296](../profile_migration_test.go#L296) `TestProfileConcurrentRegistryUpdates` | JS lưu đường dẫn và nhãn, Go lưu vị trí theo hồ sơ. |
| <a id="sync-127"></a>`116` | Đọc ổ mặc định | [profile_data.go:70](../profile_data.go#L70) `defaultAppDir`, [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Bản gốc trả ổ mặc định khi chưa có cấu hình. |

## `study/main/main/3dTn.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-35"></a>`45` | Bảo vệ cửa sổ phụ ngay lúc tạo | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture` | — | [screenshot_actions_test.go:234](../screenshot_actions_test.go#L234) `TestScreenshotProtectedWindowsRestoredOnReadFailure` | JS có đường bật bảo vệ nội dung lúc tạo. Go lọc theo cửa sổ trong lượt tự chụp. |
| <a id="desktop-36"></a>`50` | Ba kích thước cửa sổ chat rời | [popout_chat.go:15](../popout_chat.go#L15) `popoutChatDefaultW`, [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | Đối chiếu ba cặp 600×650, 520×650 và 470×570. |
| <a id="desktop-37"></a>`208` | Đặt cửa sổ chat rời nối tiếp | [popout_chat.go:20](../popout_chat.go#L20) `popoutCascadeStepX`, [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | Bước xếp lệch 18 theo ngang và 32 theo dọc có trong cả hai. |
| <a id="desktop-38"></a>`235` | Dùng khung chat hẹp trên màn hình nhỏ | [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | JS dùng ngưỡng vùng làm việc rộng 1536 để chọn 520 hoặc 600. |
| <a id="media-120"></a>`291` | Tạo cửa sổ xem ảnh riêng | [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow`, [multiwin.go:1843](../multiwin.go#L1843) `handlePhotoSubWindowEvent` | — | [multiwin_test.go:971](../multiwin_test.go#L971) `TestMultiWinNestedClosePhotoAndCallNoStateResurrection` | JS phân biệt cửa sổ ảnh theo URL, Go tạo cửa sổ SDL và xử lý sự kiện tương ứng. |
| <a id="desktop-39"></a>`325` | Mở trình ảnh MediaViewer v2 từ cửa sổ chat | [photo_viewer.go:598](../photo_viewer.go#L598) `openPhotoEntryFrom`, [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak`, [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Trình ảnh gọi bộ tạo tùy chọn v2 trong Hfa6.js. |
| <a id="desktop-40"></a>`354` | Cập nhật trạng thái khi thu nhỏ cửa sổ con | [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent`, [multiwin.go:1452](../multiwin.go#L1452) `handleSubWindowEvent` | — | [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain`, [multiwin_test.go:595](../multiwin_test.go#L595) `TestMultiWinIdleDeadlineZeroCPUAndMinimizedMainSubWake` | Sự kiện chỉ thay đổi cửa sổ con nhận lệnh. |
| <a id="desktop-41"></a>`448` | Theo dõi cửa sổ chat đang được chọn | [popout_chat.go:367](../popout_chat.go#L367) `isThreadFocusedInAnyWindow`, [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent` | — | [multiwin_test.go:1229](../multiwin_test.go#L1229) `TestMainInactiveWhileChildOwnsConversation` | Go dùng tiêu điểm từng cửa sổ và ID hội thoại. |
| <a id="desktop-42"></a>`550` | Ẩn các cửa sổ con đang hiện | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture`, [multiwin.go:490](../multiwin.go#L490) `sdlSubWindow.hide` | — | [desktop_media_regression_test.go:19](../desktop_media_regression_test.go#L19) `TestCaptureWithoutZaloHidesVisibleWindowsOnly` | JS ghi nhớ trạng thái phóng to và toàn màn hình. Go lưu các cửa sổ cần hiện lại. |
| <a id="desktop-43"></a>`578` | Phục hồi cửa sổ chính từ cửa sổ phụ | [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Điểm chung là kiểm tra thu nhỏ trước khi hiển thị. |

## `study/main/main/3t1t.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-44"></a>`58` | Giới hạn kích thước MediaViewer v2 | [multiwin.go:46](../multiwin.go#L46) `ptvWinMinW`, [multiwin.go:1701](../multiwin.go#L1701) `ensurePhotoSubWindow` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Bình thường tối thiểu 760×480, tối đa lúc mở mới 1920×1080. Go giới hạn thêm theo vùng làm việc khi màn nhỏ. |
| <a id="media-123"></a>`58` | Giới hạn kích thước trình xem | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds` | — | — | JS định nghĩa tỉ lệ 16 trên 9, tối thiểu 760 × 480, tối đa 1920 × 1080. |
| <a id="desktop-45"></a>`77` | Căn giữa cửa sổ ảnh trên màn hình | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [runtime_perf.go:889](../runtime_perf.go#L889) `displayUsableBoundsForOpener` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Tính khung trong hệ tọa độ cửa sổ mở ảnh, kể cả màn hình ở bên trái màn hình chính. |
| <a id="desktop-46"></a>`85` | Tính kích thước ban đầu và khôi phục khung ảnh | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [multiwin.go:1666](../multiwin.go#L1666) `computePTVInitialBounds` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Mở lần đầu theo 80% chiều rộng và tỷ lệ 16:9. Khung lưu được giới hạn theo vùng làm việc. |

## `study/main/main/4eKN.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-40"></a>`6` | Cấu hình mô hình gợi ý sticker | — | — | — | JS khai báo mf_sticker_v3 và giới hạn huấn luyện. Chưa thấy thuật toán tương ứng ở Go. |

## `study/main/main/5U9b.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Định nghĩa tài nguyên đếm lượt nhấp sticker. Logic xếp hạng nằm ở module khác.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-42"></a>`4` | Khai báo dữ liệu lượt nhấn sticker | [stickers.go:4216](../stickers.go#L4216) `recordRecentSticker` | — | — | Go có lịch sử sử dụng. Chưa thấy đưa lượt nhấn vào mô hình gợi ý. |

## `study/main/main/6gxp.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-32"></a>`687` | Kiểm tra tệp đầu vào OCR | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR` | — | — | Go gọi Tesseract ở trình xem ảnh. Chưa thấy cùng luồng OCR trong thanh chụp. |
| <a id="media-33"></a>`777` | Kiểm tra OCR khả dụng | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR` | — | — | Cần phân biệt khả năng OCR cục bộ với thiết lập OCR của ứng dụng gốc. |

## `study/main/main/75G/.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-31"></a>`49` | Đường dẫn ảnh và ảnh thu nhỏ đã lưu | [photo_session.go:55](../photo_session.go#L55) `downloadMediaFile` | — | [photo_session_test.go:37](../photo_session_test.go#L37) `TestPhotoSavedSessionDownloadReuseAndIsolation` | JS lưu cả đường dẫn và ảnh xem trước. Test Go kiểm việc dùng lại tệp theo phiên. |

## `study/main/main/8KBr.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-47"></a>`31` | Kích thước tối thiểu trình ảnh cũ | — | — | — | Nhánh cũ dùng 600×400. Trình MediaViewer v2 mở qua 3dTn.js và Hfa6.js dùng bộ thông số khác. |
| <a id="media-121"></a>`116` | Lưu vị trí và kích thước trình xem ảnh | [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub`, [multiwin.go:1596](../multiwin.go#L1596) `savePTVWindowBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go lưu giới hạn vị trí sau khi thay đổi cửa sổ. Test chung về lưu giới hạn. |
| <a id="desktop-48"></a>`148` | Phục hồi cửa sổ ảnh đã phóng to ở nhánh cũ | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak` | Go lấy cờ phóng to cùng khung xem ảnh đã lưu. |
| <a id="desktop-49"></a>`168` | Ghi trạng thái khi di chuyển và đóng cửa sổ ảnh cũ | [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub`, [multiwin.go:1596](../multiwin.go#L1596) `savePTVWindowBounds`, [multiwin.go:1843](../multiwin.go#L1843) `handlePhotoSubWindowEvent` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak` | Đối chiếu đường lưu riêng của trình xem ảnh. |
| <a id="media-122"></a>`191` | Khôi phục vị trí trình xem ảnh | [multiwin.go:1576](../multiwin.go#L1576) `loadPTVWindowBounds`, [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go tính lại kích thước theo màn hình đang mở. |

## `study/main/main/9iYi.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-124"></a>`61` | Không tự thoát khi trình xem ảnh hiện | [photo_viewer.go:337](../photo_viewer.go#L337) `photoViewerDetached` | — | — | Chưa xác nhận điều kiện giữ tiến trình Go khi ẩn cửa sổ chính. |
| <a id="desktop-50"></a>`219` | Hẹn giờ cập nhật lúc cửa sổ thu nhỏ | — | — | — | JS bắt đầu đếm ngược sau khi thu nhỏ và dừng khi phục hồi. Chưa thấy cơ chế cùng mục đích trong Go. |

## `study/main/main/A3j4.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-51"></a>`3` | Lệnh điều khiển cửa sổ | [desktop.go:765](../desktop.go#L765) `sdlWindowHost.Minimize`, [events.go:1004](../events.go#L1004) `maximize`, [multiwin.go:529](../multiwin.go#L529) `sdlSubWindow.minimize`, [multiwin.go:568](../multiwin.go#L568) `sdlSubWindow.toggleMaximize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS khai báo kênh IPC. Go xử lý nút trong sự kiện SDL. |

## `study/main/main/BO5E.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-20"></a>`119` | Tách loại dữ liệu tải và sao chép | [photo_session.go:55](../photo_session.go#L55) `downloadMediaFile`, [photo_viewer.go:905](../photo_viewer.go#L905) `fetchViewerPhoto` | — | [photo_session_test.go:37](../photo_session_test.go#L37) `TestPhotoSavedSessionDownloadReuseAndIsolation` | JS phân biệt bản sao với nguồn ảnh, video, tệp và liên kết. |

## `study/main/main/CFXL.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-129"></a>`9` | Tham chiếu ổ đĩa lúc gỡ ứng dụng | — | — | — | Gốc lưu chữ cái ổ bằng UninstallReference. Chưa thấy logic tương ứng trong Go. |

## `study/main/main/F58p.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-2"></a>`184` | Quyền thao tác khi chụp | [crop.go:163](../crop.go#L163) `startScreenshot`, [screenshot_actions.go:41](../screenshot_actions.go#L41) `screenshotOrigin.canAccept`, [screenshot_actions.go:52](../screenshot_actions.go#L52) `screenshotOrigin.canSendToMe` | — | [screenshot_actions_test.go:53](../screenshot_actions_test.go#L53) `TestScreenshotModeAndSidebarKeepAccountChoice` | Tách quyền chèn vào bản nháp với gửi về My Documents. |
| <a id="media-3"></a>`330` | Chèn ảnh chụp vào ô soạn | [screenshot_actions.go:101](../screenshot_actions.go#L101) `chatCrop.acceptScreenshot` | — | [screenshot_actions_test.go:100](../screenshot_actions_test.go#L100) `TestScreenshotAcceptanceKeepsSelectedPixelsUntilExplicitSend` | Chỉ đưa vùng đã chọn vào bản nháp và đợi xác nhận gửi. |
| <a id="media-4"></a>`333` | Gửi ảnh chụp cho chính mình | [screenshot_actions.go:135](../screenshot_actions.go#L135) `chatCrop.sendScreenshotToMe`, [attachment.go:293](../attachment.go#L293) `sendAttachment` | [service_file.go:369](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L369) `FileService.SendPhotoDirect` | [screenshot_actions_test.go:167](../screenshot_actions_test.go#L167) `TestScreenshotSendToMeUsesItsOwnDestinationAndGate` | Dùng đích cá nhân, tách khỏi cuộc trò chuyện đang chọn. |
| <a id="media-5"></a>`337` | Sao chép hoặc lưu ảnh chụp | [crop.go:1019](../crop.go#L1019) `chatCrop.copyToClipboard`, [crop.go:1042](../crop.go#L1042) `chatCrop.save`, [crop_capture_windows.go:132](../crop_capture_windows.go#L132) `copyNRGBAToOSClipboard` | — | [ptv_p6c_test.go:737](../ptv_p6c_test.go#L737) `TestCropP6CInteractiveHandlesMoveAnnotationsCopyAndDesktopCapture`, [media_library_test.go:725](../media_library_test.go#L725) `TestPhotoCropRegionDragSaveAndCancel` | Xử lý riêng sao chép và lưu tệp ảnh. |
| <a id="media-6"></a>`350` | Chuyển tiếp vùng chụp | [crop.go:691](../crop.go#L691) `chatCrop.forwardScreenshot` | — | [forward_dialog_test.go:388](../forward_dialog_test.go#L388) `TestForwardScreenshotSendsSelectionOnlyAfterConfirmation` | Mở hộp chọn người nhận trước khi gửi. |
| <a id="media-7"></a>`368` | Chuyển tiếp văn bản chụp màn hình | [crop.go:691](../crop.go#L691) `chatCrop.forwardScreenshot` | — | [forward_dialog_pc_test.go:130](../forward_dialog_pc_test.go#L130) `TestForwardScreenCaptureAndPhotoMultiPartNote` | Bản Go gửi ghi chú cùng ảnh. Chưa xác nhận đường chuyển tiếp văn bản OCR riêng. |
| <a id="media-8"></a>`390` | Hủy thao tác chụp | [crop.go:102](../crop.go#L102) `closeCrop` | — | [screenshot_actions_test.go:137](../screenshot_actions_test.go#L137) `TestScreenshotNoLateAttachmentOrLeakAfterCancel` | Đóng vùng chọn và ngăn gắn ảnh muộn. |
| <a id="media-9"></a>`451` | Kiểm tra OCR trong công cụ chụp | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR` | — | [ptv_p6c_test.go:164](../ptv_p6c_test.go#L164) `TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop` | Chỉ tìm thấy OCR phía trình xem ảnh. Chưa thấy kiểm tra khả năng OCR tại vùng chụp. |
| <a id="media-10"></a>`680` | Chụp màn hình có hoặc không kèm Zalo | [crop.go:163](../crop.go#L163) `startScreenshot`, [richtext.go:2177](../richtext.go#L2177) `chooseScreenshotMode` | — | [screenshot_actions_test.go:53](../screenshot_actions_test.go#L53) `TestScreenshotModeAndSidebarKeepAccountChoice` | Giữ lựa chọn chế độ và bỏ qua yêu cầu chụp trùng. |
| <a id="desktop-52"></a>`707` | Chụp màn hình không kèm Zalo | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture`, [crop.go:129](../crop.go#L129) `captureVisibleDesktop`, [crop_capture_windows.go:49](../crop_capture_windows.go#L49) `captureOSDesktopImage` | — | [desktop_media_regression_test.go:19](../desktop_media_regression_test.go#L19) `TestCaptureWithoutZaloHidesVisibleWindowsOnly`, [screenshot_actions_test.go:234](../screenshot_actions_test.go#L234) `TestScreenshotProtectedWindowsRestoredOnReadFailure` | Bỏ qua cửa sổ đã thu nhỏ. Go trả hàm phục hồi cả khi đọc ảnh thất bại. |
| <a id="media-11"></a>`708` | Ẩn cửa sổ chính và cửa sổ con khi chụp | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture`, [crop.go:129](../crop.go#L129) `captureVisibleDesktop` | — | [screenshot_actions_test.go:234](../screenshot_actions_test.go#L234) `TestScreenshotProtectedWindowsRestoredOnReadFailure`, [screenshot_actions_test.go:279](../screenshot_actions_test.go#L279) `TestScreenshotPopoutReturnsOnlyToSourceWindow` | Ẩn các cửa sổ khi cần. Trả tương tác về đúng cửa sổ nguồn. |

## `study/main/main/FEqq.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-53"></a>`12` | Thu nhỏ đúng cửa sổ | [desktop.go:765](../desktop.go#L765) `sdlWindowHost.Minimize`, [multiwin.go:529](../multiwin.go#L529) `sdlSubWindow.minimize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | Go dùng lệnh thu nhỏ riêng cho cửa sổ chính và phụ. |
| <a id="desktop-54"></a>`20` | Đổi giữa phóng to và phục hồi | [events.go:1004](../events.go#L1004) `maximize`, [multiwin.go:568](../multiwin.go#L568) `sdlSubWindow.toggleMaximize` | — | [window_caption_test.go:136](../window_caption_test.go#L136) `TestDesktopCaptionClickMinimizeAndRestoreAtDPI`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS cho phép đặt trạng thái cụ thể hoặc đảo trạng thái. |
| <a id="desktop-55"></a>`61` | Toàn màn hình cấp hệ điều hành | — | — | — | Chưa thấy lệnh tương ứng cho cửa sổ chính trong SDL. Phóng to cửa sổ là thao tác khác. |
| <a id="desktop-56"></a>`72` | Nháy biểu tượng thanh tác vụ | [desktop.go:788](../desktop.go#L788) `sdlWindowHost.Flash`, [desktop.go:1127](../desktop.go#L1127) `desktopManager.syncUnreadBadge` | — | [desktop_test.go:475](../desktop_test.go#L475) `TestTrayUnreadBadgeFlashAndPrivacy` | Go dùng hàm nháy cửa sổ SDL. |
| <a id="desktop-57"></a>`147` | Bảo vệ nội dung khi chụp màn hình | [desktop_picker.go:100](../desktop_picker.go#L100) `hideWindowsForCapture` | — | [screenshot_actions_test.go:234](../screenshot_actions_test.go#L234) `TestScreenshotProtectedWindowsRestoredOnReadFailure` | JS đặt bảo vệ cấp cửa sổ. Go ẩn cửa sổ khi tự chụp, chưa thấy phần ngăn ứng dụng khác chụp trên Windows. |
| <a id="desktop-58"></a>`423` | Mở trình xem ảnh riêng | [photo_viewer.go:598](../photo_viewer.go#L598) `openPhotoEntryFrom`, [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak` | Trình xem ảnh HTML được thay bằng cửa sổ SDL. |
| <a id="desktop-59"></a>`947` | Thoát ứng dụng | [desktop.go:1338](../desktop.go#L1338) `desktopManager.quitFromTray`, [desktop.go:807](../desktop.go#L807) `sdlWindowHost.RequestQuit` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Go gửi yêu cầu thoát qua hàng đợi SDL. |
| <a id="desktop-60"></a>`1016` | Biểu tượng số chưa đọc trên Windows | [desktop.go:1127](../desktop.go#L1127) `desktopManager.syncUnreadBadge`, [desktop.go:1071](../desktop.go#L1071) `desktopManager.computeTrayState`, [tray_windows.go:238](../tray_windows.go#L238) `winShellHost.updateTrayIconLocked` | — | [desktop_test.go:475](../desktop_test.go#L475) `TestTrayUnreadBadgeFlashAndPrivacy` | JS đặt biểu tượng phủ trên thanh tác vụ. Đường Go này cập nhật khay. |
| <a id="sync-46"></a>`1375` | IPC · khai báo hủy đồng bộ | [phone_transfer.go:3885](../phone_transfer.go#L3885) `PhoneTransferManager.recoverSavedTransfer` | [service_cloud.go:521](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L521) `CloudService.CancelPullMobileMsg` | [phone_transfer_test.go:1112](../phone_transfer_test.go#L1112) `TestPhoneTransferMidTransferCancelAndCleanup` | Thông báo hủy từ renderer qua tiến trình chính. |
| <a id="sync-47"></a>`1443` | IPC · xử lý hủy đồng bộ | [transfer_recovery.go:135](../transfer_recovery.go#L135) `network.recoverPhoneTransfer`, [phone_transfer.go:3885](../phone_transfer.go#L3885) `PhoneTransferManager.recoverSavedTransfer` | — | [transfer_wait_test.go:65](../transfer_wait_test.go#L65) `TestRecoverOrphanedActiveV2SessionDisposesAndShowsRetry` | Chuyển tiếp lý do hủy tới Htpd. |
| <a id="media-12"></a>`1868` | Nhận lệnh chụp kèm hội thoại nguồn | [screenshot_actions.go:23](../screenshot_actions.go#L23) `newScreenshotOrigin`, [crop.go:163](../crop.go#L163) `startScreenshot` | — | [screenshot_actions_test.go:279](../screenshot_actions_test.go#L279) `TestScreenshotPopoutReturnsOnlyToSourceWindow` | JS truyền mã hội thoại qua IPC. Go chụp lại ngữ cảnh tại lúc mở. |
| <a id="media-13"></a>`1878` | Đọc ảnh từ clipboard | [paste.go:57](../paste.go#L57) `readClipboardImages`, [paste_windows.go:39](../paste_windows.go#L39) `clipboardMedia` | — | [paste_test.go:208](../paste_test.go#L208) `TestPasteClipboardImagePNGAndDIBLifecycle` | JS kiểm tra đường dẫn từ clipboard, Go có đường đọc PNG và DIB. |
| <a id="media-14"></a>`3055` | Báo tin đa phương tiện nhận từ đồng bộ | [transfer_completion.go:40](../transfer_completion.go#L40) `network.refreshTransferredHistory` | — | — | JS chuyển danh sách sang tiến trình giao diện. Chưa xác nhận luồng tự tải tương đương sau V2. |
| <a id="sync-49"></a>`3056` | IPC · khai báo báo tin media | — | — | — | Sự kiện noti-receive-media-msg dùng cho các tin có tệp vừa nhận. |
| <a id="sync-50"></a>`3065` | IPC · nhận danh sách media | — | — | — | Chuyển tiếp danh sách tới j6F3 để báo cho cửa sổ. |
| <a id="desktop-61"></a>`3580` | Kênh tạo, đóng và bấm thông báo | [desktop.go:1722](../desktop.go#L1722) `desktopManager.dispatchNotification`, [desktop.go:1826](../desktop.go#L1826) `desktopManager.handleNotificationClick` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Đối chiếu vòng đời và thao tác mở thông báo. |
| <a id="desktop-62"></a>`3863` | Kiểm tra khả năng hiển thị thông báo | [notif_popup_windows.go:784](../notif_popup_windows.go#L784) `newNativePopupDriver`, [desktop.go:2026](../desktop.go#L2026) `execNotifyDriver.Show` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Go chọn bộ hiển thị theo hệ điều hành. |
| <a id="desktop-63"></a>`3884` | Tạo thông báo hệ điều hành | [notif_popup_windows.go:836](../notif_popup_windows.go#L836) `winPopupNotifyDriver.Show`, [notif_render.go:778](../notif_render.go#L778) `renderNotificationCard` | — | [notif_render_test.go:18](../notif_render_test.go#L18) `TestNotifRenderLightDarkAndPixels` | Có cả đường tạo thông báo hệ điều hành và đường popup riêng trong JS. |
| <a id="desktop-64"></a>`3896` | Đóng thông báo | [notif_popup_windows.go:870](../notif_popup_windows.go#L870) `winPopupNotifyDriver.Close` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Đường đóng phía Windows. |

## `study/main/main/Hfa6.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-65"></a>`9` | Quản lý các cửa sổ phụ theo ID | [multiwin.go:263](../multiwin.go#L263) `registerSubWindow`, [multiwin.go:307](../multiwin.go#L307) `subWindowByID`, [multiwin.go:451](../multiwin.go#L451) `sdlSubWindow.close`, [multiwin.go:1033](../multiwin.go#L1033) `destroySubWindow` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | JS đóng đối tượng cũ khi đặt lại cùng ID. Go quản lý riêng ID SDL và hội thoại. |
| <a id="desktop-66"></a>`50` | Đưa cửa sổ ảnh có sẵn ra trước | [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow`, [multiwin.go:501](../multiwin.go#L501) `sdlSubWindow.raise` | — | [multiwin_test.go:704](../multiwin_test.go#L704) `TestMultiWinSDL2LiveWindowsRenderAndZeroTextureLeak` | Hiển thị lại và lấy tiêu điểm. Go phục hồi trước nếu đã thu nhỏ. |
| <a id="desktop-67"></a>`146` | Lưu kích thước và vị trí popup | [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub`, [runtime_perf.go:955](../runtime_perf.go#L955) `scheduleWindowBoundsSave` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Đã thấy lưu khung chính và ảnh trong Go. Chưa xác nhận mọi loại popup. |
| <a id="desktop-68"></a>`179` | Áp dụng ngưỡng tối thiểu của MediaViewer v2 | [multiwin.go:46](../multiwin.go#L46) `ptvWinMinW`, [multiwin.go:1701](../multiwin.go#L1701) `ensurePhotoSubWindow` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Tùy chọn cửa sổ v2 lấy giới hạn từ hằng số trong 3t1t.js. |

## `study/main/main/Htpd.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-48"></a>`119` | IPC · hết phiên đồng bộ | [transfer_recovery.go:135](../transfer_recovery.go#L135) `network.recoverPhoneTransfer`, [phone_transfer.go:3885](../phone_transfer.go#L3885) `PhoneTransferManager.recoverSavedTransfer` | — | [transfer_wait_test.go:65](../transfer_wait_test.go#L65) `TestRecoverOrphanedActiveV2SessionDisposesAndShowsRetry` | Bản gốc khởi động lại thành phần và dọn đường dẫn khi hết phiên. Go dùng cơ chế khôi phục riêng. |

## `study/main/main/IUBu.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Đọc cờ di chuyển từ kho cấu hình có theo dõi thay đổi. Có bộ nhớ đệm, cho đọc lại và trả false khi lỗi.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-136"></a>`9` | Dấu hoàn thành chuyển dữ liệu | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart` | JS lưu cờ hoàn tất. Go xóa nguồn chuyển đang chờ khỏi cấu hình sau khi sao chép thành công. |

## `study/main/main/IeyM.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-69"></a>`3` | Chọn cửa sổ nhận lệnh | [multiwin.go:307](../multiwin.go#L307) `subWindowByID`, [multiwin.go:413](../multiwin.go#L413) `windowPtrByID`, [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent` | — | [multiwin_test.go:125](../multiwin_test.go#L125) `TestMultiWinEventWindowIDOffsets`, [window_caption_test.go:176](../window_caption_test.go#L176) `TestPopoutCaptionClickRestoreAndCloseNeverTargetsMain` | JS tra ID rồi mới dùng bên gửi. Go phân luồng theo ID cửa sổ SDL. |

## `study/main/main/IpzU.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-56"></a>`24` | Thư mục dữ liệu người dùng | [profile_data.go:70](../profile_data.go#L70) `defaultAppDir`, [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_data_test.go:13](../profile_data_test.go#L13) `TestParseLaunchArgsProfileAndDataDir`, [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Bản gốc lấy userData từ Electron. Go chọn gốc theo hồ sơ. |
| <a id="sync-134"></a>`47` | Gốc thư mục sau chuyển dữ liệu | [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir`, [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles` | Bản gốc phân biệt ổ mặc định và ổ đích khi dựng đường dẫn. |
| <a id="sync-135"></a>`103` | Thư mục Zalo PC đang dùng | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir`, [profile_data.go:582](../profile_data.go#L582) `appDir` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Bản đồng bộ và bất đồng bộ cùng tra ổ tài nguyên mặc định hoặc đã cấu hình. |
| <a id="sync-57"></a>`440` | Ổ lưu tài nguyên Windows | [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir`, [profile_data.go:472](../profile_data.go#L472) `migrateProfileData`, [profile_data.go:627](../profile_data.go#L627) `saveProfileDataDir` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles`, [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart` | Bản gốc kiểm tra trạng thái di chuyển và ổ đã chọn. Go lưu vị trí riêng cho từng hồ sơ. |
| <a id="sync-58"></a>`544` | Thư mục ảnh theo hội thoại | [attachment.go:571](../attachment.go#L571) `safeDownloadDir`, [photo_saved_index.go:67](../photo_saved_index.go#L67) `savedPhotoCache.attach` | — | [photo_saved_index_test.go:49](../photo_saved_index_test.go#L49) `TestSavedPhotoIndexReopen`, [photo_saved_index_test.go:80](../photo_saved_index_test.go#L80) `TestSavedPhotoIndexScopes` | Bản gốc yêu cầu cả tài khoản lẫn hội thoại để dựng đường dẫn ảnh. Bố cục Go khác. |

## `study/main/main/JLyq.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-30"></a>`126` | Điều kiện tắt cache khi tải ảnh | [profiles.go:838](../profiles.go#L838) `fetchImageSizedStatus`, [attachment.go:594](../attachment.go#L594) `openSafeMediaStreamInfo` | — | — | Phải có cờ net_req_cache_disable và đúng nhóm áp dụng thì JS mới đặt các header bỏ cache. |
| <a id="media-26"></a>`173` | Phản hồi khi nguồn báo 404 | [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo`, [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry` | Go phân loại mã HTTP. Chưa thấy dùng lại kết quả 404 của lượt trước như JS. |
| <a id="media-27"></a>`210` | Chuyển hướng tải tệp | [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo` | — | [media_library_test.go:578](../media_library_test.go#L578) `TestAttachmentSafeDownloadLimitsAndChecksums` | Go kiểm lại máy chủ đích khi chuyển hướng và giới hạn số bước. |
| <a id="media-28"></a>`590` | Bỏ cache khi yêu cầu tải lại | [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus`, [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry` | Hai đường GET đã đọc chưa đặt cờ HTTP bỏ cache như tùy chọn disableCache của JS. |

## `study/main/main/Kn1R.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-21"></a>`110` | Sáu hàng đợi tải dữ liệu | [message_cards.go:3856](../message_cards.go#L3856) `startFileCardDownloadFor`, [photo_preview_cache.go:58](../photo_preview_cache.go#L58) `avatarCache.prioritizeVisiblePreviews` | — | [photo_preview_quality_test.go:31](../photo_preview_quality_test.go#L31) `TestPhotoFastScrollPrioritizesCurrentViewport` | Go có ưu tiên theo khung nhìn. Chưa thấy đủ sáu hàng đợi gồm tải tay, tự tải và đồng bộ. |
| <a id="media-22"></a>`150` | Tăng độ ưu tiên cho mục chờ | [image_prefetch.go:94](../image_prefetch.go#L94) `avatarCache.promotePrefetchedImage`, [photo_preview_cache.go:58](../photo_preview_cache.go#L58) `avatarCache.prioritizeVisiblePreviews` | — | [photo_preview_quality_test.go:31](../photo_preview_quality_test.go#L31) `TestPhotoFastScrollPrioritizesCurrentViewport`, [photo_preview_quality_test.go:84](../photo_preview_quality_test.go#L84) `TestPhotoVisibleSetDoesNotRotate` | Go ưu tiên ảnh đang thấy. JS chọn theo khóa và nguồn yêu cầu. |
| <a id="media-23"></a>`439` | Hủy tác vụ đang tải | [message_cards.go:3938](../message_cards.go#L3938) `cancelFileCardDownload` | — | — | Đã thấy nhánh hủy tải trên thẻ tệp. |
| <a id="media-24"></a>`617` | Chuyển tiến độ về cửa sổ yêu cầu | [message_cards.go:3856](../message_cards.go#L3856) `startFileCardDownloadFor` | — | [integration_extra_test.go:22](../integration_extra_test.go#L22) `TestAttachmentDownloadIsolation` | Test cô lập tải tệp. Cần kiểm tra tiến độ ở cửa sổ phụ. |
| <a id="media-25"></a>`643` | Kiểm tra đầu vào khi tải | [attachment.go:571](../attachment.go#L571) `safeDownloadDir`, [attachment.go:634](../attachment.go#L634) `safeDownloadAttachment`, [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo` | — | [media_library_test.go:578](../media_library_test.go#L578) `TestAttachmentSafeDownloadLimitsAndChecksums` | Go kiểm đường dẫn, nguồn và kích thước. JS còn phân biệt nguồn nội bộ với URL dữ liệu. |

## `study/main/main/KsVl.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-135"></a>`6` | Phân loại lý do ngừng tự tải | — | — | — | JS có mã riêng khi tắt tự tải, quá giới hạn hoặc sai kích thước. Chưa gán các mã này cho lỗi HTTP thông thường. |

## `study/main/main/LN23.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-130"></a>`32` | Kiểm tra thư mục cha | [profile_data.go:594](../profile_data.go#L594) `existingProfileParent`, [profile_data.go:615](../profile_data.go#L615) `checkProfileMoveSpace` | — | [profile_migration_test.go:244](../profile_migration_test.go#L244) `TestProfileMoveChecksNearestExistingParent` | Gốc thử quyền đọc ghi ở thư mục cha tồn tại. Go tìm thư mục cha để kiểm tra dung lượng. |
| <a id="sync-131"></a>`84` | Kiểm tra ổ đang chọn | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_migration_test.go:336](../profile_migration_test.go#L336) `TestProfileUnavailableTargetStillLocksSource` | Kiểm tra nơi lưu media và tin nhắn trước khi sử dụng ổ khác. |

## `study/main/main/NPVW.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-79"></a>`3` | Chọn màn hình đặt cửa sổ | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [runtime_perf.go:821](../runtime_perf.go#L821) `clampWindowBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Hàm JS chọn màn hình gần con trỏ. Trình xem ảnh Go chọn theo cửa sổ mở ảnh. |
| <a id="desktop-80"></a>`9` | Kiểm tra khung cửa sổ trong vùng làm việc | [runtime_perf.go:821](../runtime_perf.go#L821) `clampWindowBounds`, [multiwin.go:1666](../multiwin.go#L1666) `computePTVInitialBounds` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Go giới hạn lại khung đã lưu theo màn hình hiện tại. |

## `study/main/main/R2CK.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-132"></a>`10` | Sự kiện đóng cơ sở dữ liệu | [archive.go:1198](../archive.go#L1198) `archive.Close` | — | — | Khai báo tín hiệu bắt đầu và kết thúc đóng kho. Go quản lý trực tiếp. |
| <a id="sync-133"></a>`12` | Sự kiện hủy phiên | [phone_transfer.go:3885](../phone_transfer.go#L3885) `PhoneTransferManager.recoverSavedTransfer` | — | [phone_transfer_test.go:1112](../phone_transfer_test.go#L1112) `TestPhoneTransferMidTransferCancelAndCleanup` | Khai báo sync-msg-abort mà FEqq chuyển cho Htpd. |

## `study/main/main/XDOQ.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-85"></a>`12` | Theo dõi cửa sổ đang hiện và có tiêu điểm | [events.go:946](../events.go#L946) `mainChatExposed`, [events.go:964](../events.go#L964) `windowActiveForSeen`, [runtime_perf.go:518](../runtime_perf.go#L518) `shouldRenderFrame` | — | [multiwin_test.go:595](../multiwin_test.go#L595) `TestMultiWinIdleDeadlineZeroCPUAndMinimizedMainSubWake`, [perf_p3_test.go:243](../perf_p3_test.go#L243) `TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing` | Đối chiếu các trạng thái ẩn, thu nhỏ và mất tiêu điểm. |

## `study/main/main/ZG3m.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-137"></a>`16` | Cấu hình chuyển thư mục media | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart` | JS định nghĩa tên thư mục media, giới hạn và độ trễ thử lại. Go chuyển cả hồ sơ khi mở lại. |

## `study/main/main/ZQzv.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-86"></a>`590` | Hoãn ghi vị trí cửa sổ sau khi thay đổi kích thước | [runtime_perf.go:955](../runtime_perf.go#L955) `scheduleWindowBoundsSave`, [runtime_perf.go:991](../runtime_perf.go#L991) `flushWindowBoundsIfDue` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | JS bỏ qua cửa sổ ẩn hoặc thu nhỏ và lưu cả thông tin màn hình. |
| <a id="desktop-87"></a>`803` | Tạm đưa cửa sổ lên trên | [desktop.go:776](../desktop.go#L776) `sdlWindowHost.PulseOnTop` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Go bật rồi tắt trạng thái luôn ở trên khi đưa ứng dụng ra trước. |

## `study/main/main/gq9c.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Đăng ký tên dịch vụ quản lý đường dẫn ổ Windows. File này không có phần đo dung lượng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-128"></a>`2` | Khai báo dịch vụ quản lý ổ đĩa | [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir` | — | — | Định danh dịch vụ Windows, phần triển khai nằm tại 3Q1S. |

## `study/main/main/hwZC.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Khai báo tên tài nguyên điểm sticker. File này không chứa thuật toán tính điểm.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-44"></a>`2` | Định danh tài nguyên điểm sticker | — | — | — | Chưa thấy tài nguyên chấm điểm tương ứng trong Go. |

## `study/main/main/iFDN.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-138"></a>`12` | Gốc mặc định của cơ sở dữ liệu | [profile_data.go:70](../profile_data.go#L70) `defaultAppDir`, [archive.go:305](../archive.go#L305) `openArchiveContext` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | JS trỏ mặc định tới userData. Go mở history.db trong kho của tài khoản. |
| <a id="sync-139"></a>`18` | Xác định thư mục DB | [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir`, [archive.go:233](../archive.go#L233) `archiveIdentity` | — | [profile_migration_test.go:85](../profile_migration_test.go#L85) `TestProfileMoveRejectsNestedTargetByAlias` | Gốc kiểm tra đường dẫn tuyệt đối, về thư mục mặc định khi cấu hình không hợp lệ. |
| <a id="sync-140"></a>`32` | Chọn nơi lưu DB mới | [profile_data.go:627](../profile_data.go#L627) `saveProfileDataDir`, [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen`, [profile_migration_test.go:46](../profile_migration_test.go#L46) `TestProfileFolderPickerDoesNotMoveBeforeSave` | Gốc lưu đường dẫn đã chuẩn hóa. Go hẹn chuyển vào lần mở ứng dụng kế tiếp. |
| <a id="sync-141"></a>`36` | Chuyển giữa ổ gốc và ổ đích | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData`, [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles`, [profile_migration_test.go:336](../profile_migration_test.go#L336) `TestProfileUnavailableTargetStillLocksSource` | Gốc có quy tắc riêng khi quay lại ổ cũ. Go giữ kho nguồn khi đích không dùng được. |

## `study/main/main/j6F3.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-15"></a>`433` | Phím tắt chụp màn hình | [events.go:1693](../events.go#L1693) `keyWithModsAlt`, [actions.go:112](../actions.go#L112) `activeScreenshotHotkeyLabel` | — | [screenshot_actions_test.go:53](../screenshot_actions_test.go#L53) `TestScreenshotModeAndSidebarKeepAccountChoice` | Ctrl+Alt+S chụp kèm Zalo, Ctrl+Alt+A ẩn cửa sổ. |
| <a id="media-16"></a>`451` | Đăng ký phím tắt toàn hệ thống | [events.go:3388](../events.go#L3388) `matchConfiguredHotkey` | — | — | Bản gốc đăng ký globalShortcut và xử lý phím đã có chủ. Go mới nhận phím SDL khi ứng dụng nhận sự kiện. |
| <a id="desktop-70"></a>`490` | Mở lại cửa sổ thu nhỏ | [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Khôi phục cửa sổ trước khi lấy tiêu điểm. |
| <a id="desktop-71"></a>`534` | Mở từ khay hệ thống | [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray`, [desktop.go:1353](../desktop.go#L1353) `desktopManager.triggerTrayAction` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Đối chiếu đường mở từ khay. |
| <a id="desktop-72"></a>`1075` | Đóng cửa sổ chính | [desktop.go:738](../desktop.go#L738) `sdlWindowHost.Hide`, [desktop.go:1262](../desktop.go#L1262) `desktopManager.handleCloseRequest`, [desktop.go:1277](../desktop.go#L1277) `desktopManager.hideToTray` | — | [desktop_caption_windows_test.go:5](../desktop_caption_windows_test.go#L5) `TestWindowsTrayCloseRestoresMaximizedMainOnly`, [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Windows bỏ phóng to trước khi ẩn. Go vẫn thoát nếu tắt tùy chọn xuống khay hay thiếu khay. |
| <a id="desktop-73"></a>`1103` | Lưu khung sau khi đổi kích thước | [runtime_perf.go:955](../runtime_perf.go#L955) `scheduleWindowBoundsSave`, [runtime_perf.go:991](../runtime_perf.go#L991) `flushWindowBoundsIfDue` | — | [perf_p3_test.go:541](../perf_p3_test.go#L541) `TestPerfP3WindowBoundsClampAndPersistence` | Ghi trễ để gộp nhiều sự kiện thay đổi liên tiếp. |
| <a id="desktop-74"></a>`1127` | Nhận biết cửa sổ chính đã thu nhỏ | [events.go:2587](../events.go#L2587) `handleLoopEvent`, [runtime_perf.go:518](../runtime_perf.go#L518) `shouldRenderFrame` | — | [perf_p3_test.go:243](../perf_p3_test.go#L243) `TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing` | Go dùng trạng thái cửa sổ để bỏ qua lượt vẽ. |
| <a id="desktop-75"></a>`2006` | Menu khay hệ thống | [desktop.go:990](../desktop.go#L990) `desktopManager.buildTrayMenu`, [tray_windows.go:263](../tray_windows.go#L263) `winShellHost.showTrayContextMenu` | — | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Khi đã đăng nhập, JS có mục đổi trạng thái online hoặc bận. Menu Go thiếu mục này và có thêm thao tác ẩn. |
| <a id="desktop-76"></a>`2287` | Định danh ứng dụng trên thanh tác vụ Windows | [tray_windows.go:44](../tray_windows.go#L44) `init` | — | [taskbar_identity_windows_test.go:12](../taskbar_identity_windows_test.go#L12) `TestWindowsTaskbarIdentity` | Go dùng định danh riêng để tách ứng dụng gốc. |
| <a id="media-17"></a>`2574` | Kích hoạt tự tải ảnh sau khi nhận tin | [image_prefetch.go:135](../image_prefetch.go#L135) `avatarCache.tickImagePrefetch` | — | — | Go có tải trước ảnh theo vùng nhìn. Chưa thấy hàng đợi riêng sau đồng bộ. |
| <a id="sync-51"></a>`2574` | IPC · kích hoạt tải media | — | — | — | Đẩy trigger-auto-download đến renderer nếu còn cửa sổ. |

## `study/main/main/j6Qk.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-77"></a>`31` | Cửa sổ thông báo nổi không có viền | [notif_popup_windows.go:398](../notif_popup_windows.go#L398) `winShellHost.runLoop`, [notif_popup_windows.go:554](../notif_popup_windows.go#L554) `winShellHost.commitPopupBitmap`, [notif_render.go:778](../notif_render.go#L778) `renderNotificationCard` | — | [notif_render_test.go:18](../notif_render_test.go#L18) `TestNotifRenderLightDarkAndPixels` | JS tạo cửa sổ trong suốt nằm trên cùng và ẩn khỏi thanh tác vụ. |
| <a id="desktop-78"></a>`61` | Đặt thông báo góc dưới phải | [notif_popup_windows.go:522](../notif_popup_windows.go#L522) `queryPrimaryWorkAreaAndScale`, [notif_popup_windows.go:548](../notif_popup_windows.go#L548) `computeWinPopupPosition` | — | [notif_render_test.go:18](../notif_render_test.go#L18) `TestNotifRenderLightDarkAndPixels` | Cả hai chọn vùng làm việc màn hình chính. Test chỉ kiểm tra ảnh render. |
| <a id="media-126"></a>`126` | Thay đổi màn hình trong công cụ chụp | [crop.go:122](../crop.go#L122) `captureDesktopScreen`, [crop_capture_windows.go:40](../crop_capture_windows.go#L40) `desktopCaptureBounds` | — | [screenshot_actions_test.go:214](../screenshot_actions_test.go#L214) `TestScreenshotUnevenDisplaysAndCoalescedRelease` | JS phản ứng khi thêm, gỡ hoặc đổi thông số màn hình. Test Go kiểm nhiều màn hình, chưa kiểm rút cáp lúc đang chụp. |

## `study/main/main/jVS+.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-59"></a>`13` | Bộ nhớ đệm đường dẫn dữ liệu | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir`, [profile_data.go:582](../profile_data.go#L582) `appDir` | — | [profile_data_test.go:13](../profile_data_test.go#L13) `TestParseLaunchArgsProfileAndDataDir` | Electron bọc hàm đọc đường dẫn bằng bộ nhớ đệm. Go chọn vị trí khi mở hồ sơ. |
| <a id="sync-60"></a>`103` | Bộ nhớ đệm thư mục media | — | — | — | Gốc dùng LRU cho đường dẫn video, thoại và các loại tệp. Chưa xác nhận cơ chế tương ứng trong Go. |

## `study/main/main/m6FW.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-29"></a>`165` | Lỗi độ dài dữ liệu tải | [attachment.go:634](../attachment.go#L634) `safeDownloadAttachment`, [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo` | — | [media_library_test.go:578](../media_library_test.go#L578) `TestAttachmentSafeDownloadLimitsAndChecksums` | Đối chiếu kiểm kích thước. Chưa xác nhận số lần thử lại theo từng loại. |
| <a id="media-30"></a>`392` | Tải ảnh riêng với tệp | [photo_viewer.go:905](../photo_viewer.go#L905) `fetchViewerPhoto`, [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry` | Bản Go phân đường xem lớn và ảnh trong dòng tin. |

## `study/main/main/oRsZ.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-45"></a>`3060` | Lưu thông tin và khung hình sticker | [stickers.go:3175](../stickers.go#L3175) `hydrateStickerMeta`, [stickers.go:1542](../stickers.go#L1542) `newStickerSpritePlayer` | [service_sticker.go:101](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L101) `StickerService.GetDetail` | [emoji_sticker_test.go:284](../emoji_sticker_test.go#L284) `TestStickerParseAndMetadataPreservation`, [internal/inbox/r3_inbox_test.go:118](../internal/inbox/r3_inbox_test.go#L118) `TestR3InboxStickerAnimationMetadataPreserved` | Go có thông tin ảnh động. Cần đối chiếu độ bền dữ liệu qua lần mở tiếp theo. |
| <a id="media-46"></a>`3186` | Lưu lịch sử dùng sticker | [stickers.go:4216](../stickers.go#L4216) `recordRecentSticker`, [stickers.go:4198](../stickers.go#L4198) `recentStickersForAccount` | — | — | JS có bảng theo thời điểm. Go ghi danh sách gần đây theo tài khoản. |

## `study/main/main/pRPw.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-81"></a>`156` | Khởi động lại ngầm khi cửa sổ ẩn | — | — | — | JS kiểm tra trạng thái ẩn hoặc thu nhỏ trước khi khởi động lại. Chưa ghép được đường tương đương trong Go. |
| <a id="media-125"></a>`274` | Trì hoãn tự khởi động lại khi đang xem ảnh | — | — | — | Chưa thấy bộ tự khởi động lại do nhàn rỗi tương ứng ở Go. |

## `study/main/main/rw62.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-31"></a>`263` | Mặc định cache tải tệp | [profiles.go:838](../profiles.go#L838) `fetchImageSizedStatus`, [attachment.go:594](../attachment.go#L594) `openSafeMediaStreamInfo` | — | — | Mặc định tắt net_req_cache_disable và danh sách trống. Không có căn cứ ép bỏ cache với mọi yêu cầu. |

## `study/main/main/sF7.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-82"></a>`53` | Đo thời gian cửa sổ bị thu nhỏ | — | — | — | JS đo khoảng rảnh đến khi lấy lại tiêu điểm. Chưa ghép với bộ đo tương đương trong Go. |

## `study/main/main/tG6E.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Bọc get và set của kho cấu hình cho vị trí cuối của trình ảnh, có giá trị dự phòng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-134"></a>`19` | Khóa lưu kích thước trình xem ảnh | [multiwin.go:1596](../multiwin.go#L1596) `savePTVWindowBounds`, [multiwin.go:1576](../multiwin.go#L1576) `loadPTVWindowBounds` | — | — | Khai báo nơi lưu tọa độ cuối của cửa sổ ảnh. |

## `study/main/main/tGN0.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="desktop-83"></a>`5282` | Tạm dừng tác vụ khi thu nhỏ | [runtime_perf.go:518](../runtime_perf.go#L518) `shouldRenderFrame` | — | [multiwin_test.go:595](../multiwin_test.go#L595) `TestMultiWinIdleDeadlineZeroCPUAndMinimizedMainSubWake`, [perf_p3_test.go:243](../perf_p3_test.go#L243) `TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing` | JS hủy bộ hẹn giờ dò trạng thái rảnh. Go có đường giảm vẽ khi ẩn, chưa xác nhận điều kiện rảnh trùng nhau. |
| <a id="desktop-84"></a>`6156` | Kích hoạt cửa sổ khi mở lần hai | [main.go:127](../main.go#L127) `handleSingleInstanceIPC`, [single_instance_windows.go:73](../single_instance_windows.go#L73) `acquireProfileInstance`, [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray` | — | [perf_p3_test.go:588](../perf_p3_test.go#L588) `TestPerfP3SingleInstanceIPCRoundtrip` | Đối chiếu việc chuyển yêu cầu sang tiến trình đang có. |
| <a id="media-34"></a>`6489` | Đọc điểm xếp hạng sticker từ đĩa | — | — | — | JS có kho điểm riêng. Chưa tìm thấy kho Go tương đương. |
| <a id="media-35"></a>`6537` | Đọc quan hệ mục và sticker | — | — | — | Tài nguyên cục bộ dùng cho mô hình gợi ý. |
| <a id="media-36"></a>`6558` | Đọc dữ liệu sticker theo từ khóa | [sticker_suggestion.go:27](../sticker_suggestion.go#L27) `parseStickerDictionary`, [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:232](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L232) `StickerService.SuggestKeywords`, [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_test.go:28](../sticker_suggestion_test.go#L28) `TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches` | Go lấy từ điển qua API và nhớ kết quả theo cụm từ. Chưa thấy cùng loại dữ liệu huấn luyện. |
| <a id="media-37"></a>`6644` | Lập tập sticker cùng từ khóa | [sticker_suggestion.go:54](../sticker_suggestion.go#L54) `stickerDictionary.match` | — | [sticker_suggestion_test.go:19](../sticker_suggestion_test.go#L19) `TestStickerSuggestionPhraseMatching` | Go khớp cụm từ. Chưa thấy đoạn dựng đồ thị liên hệ cho mô hình xếp hạng. |
| <a id="media-38"></a>`7070` | Lấy mẫu cho mô hình gợi ý | — | — | — | Chưa thấy bộ lấy mẫu từ chỉ mục sticker trong Go. |

## `study/main/main/tdV2.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-18"></a>`24` | Phân loại lượt tải | [message_cards.go:3856](../message_cards.go#L3856) `startFileCardDownloadFor`, [photo_viewer.go:905](../photo_viewer.go#L905) `fetchViewerPhoto`, [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry` | Go chia đường tải tệp, ảnh xem lớn và ảnh trong chat. |
| <a id="media-19"></a>`34` | Thông báo tiến độ và hủy tải | [message_cards.go:3856](../message_cards.go#L3856) `startFileCardDownloadFor`, [message_cards.go:3938](../message_cards.go#L3938) `cancelFileCardDownload` | — | — | Go quản lý trạng thái trên thẻ tệp. Chưa đối chiếu đủ các kênh IPC. |

## `study/main/main/tjgS.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-61"></a>`263` | Thông báo đã đóng cơ sở dữ liệu | [archive.go:1198](../archive.go#L1198) `archive.Close`, [archive.go:1202](../archive.go#L1202) `archive.close` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles` | Bản gốc đợi tín hiệu từ các client. Go đóng kho trực tiếp, không có IPC Electron. |

## `study/main/main/vKQV.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Khai báo tên tài nguyên nối mã mục với sticker.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-43"></a>`2` | Định danh tài nguyên mục sang sticker | — | — | — | Nơi khai báo khóa tài nguyên, bộ dùng nằm trong tGN0. |

## `study/main/main/xE0C.js`

File gốc `upstream/main-dist/main.js`.

**Đã đọc hết JS** · Phân loại sticker, GIF và dạng chưa biết. Đăng ký tài nguyên từ khóa gợi ý.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-41"></a>`8` | Khai báo tài nguyên từ khóa sticker | [sticker_suggestion.go:27](../sticker_suggestion.go#L27) `parseStickerDictionary` | [service_sticker.go:232](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L232) `StickerService.SuggestKeywords` | [sticker_suggestion_test.go:19](../sticker_suggestion_test.go#L19) `TestStickerSuggestionPhraseMatching` | Chỉ đối chiếu vai trò từ điển. Tệp JS này không có logic xếp hạng. |

## `study/main/main/yzvR.js`

File gốc `upstream/main-dist/main.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-39"></a>`12` | Nạp tài nguyên gợi ý sticker | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:232](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L232) `StickerService.SuggestKeywords`, [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_test.go:198](../sticker_suggestion_test.go#L198) `TestStickerSuggestionsRespectAccountTimingAndLimit` | JS lấy cả điểm và lượt nhấn. Go dùng từ điển cùng dịch vụ gợi ý, chưa thấy cùng bộ xếp hạng. |

## `study/main/migration/IUBu.js`

File gốc `upstream/main-dist/migration.js`.

**Đã đọc hết JS** · Bản thuộc gói migration đọc và lưu đệm cờ chuyển thư mục, khi có lỗi thì trả false.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-9"></a>`21` | Đọc trạng thái di chuyển | [profile_data.go:264](../profile_data.go#L264) `readProfileRegistry`, [profile_data.go:368](../profile_data.go#L368) `configuredProfileDir` | — | [profile_migration_test.go:367](../profile_migration_test.go#L367) `TestProfileReadOnlyProbeCannotStartMove` | JS đọc cờ hoàn tất từ cấu hình migration. Go dùng trạng thái thư mục nguồn còn chờ chuyển. |

## `study/main/migration/KC1c.js`

File gốc `upstream/main-dist/migration.js`.

**Đã đọc hết JS** · Tạo nhãn thành công, lỗi, bỏ qua, đổi tên và sao chép. Hàm gửi thống kê trong module này có thân rỗng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-12"></a>`21` | Thống kê di chuyển Electron | — | — | — | Tạo nhãn cho từng kết quả di chuyển. Hàm sendLogGa trong file này có thân rỗng. Chưa tìm thấy hàm tương đương trong Go. |

## `study/main/migration/Qpln.js`

File gốc `upstream/main-dist/migration.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-14"></a>`74` | Sao chép tệp bất đồng bộ | [profile_data.go:398](../profile_data.go#L398) `copyProfileTree` | — | — | Module tiện ích nhận callback cho từng tệp. Go thực hiện vòng duyệt khi mở lại, không sao chép lúc SQLite đang mở. |

## `study/main/migration/ZG3m.js`

File gốc `upstream/main-dist/migration.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-10"></a>`1` | Khai báo các trường kết quả di chuyển | [profile_data.go:264](../profile_data.go#L264) `readProfileRegistry` | — | — | Bản gốc có nhiều mốc thời gian và trạng thái riêng. Chưa có đối chiếu cho toàn bộ các trường trong Go. |

## `study/main/migration/hj6s.js`

File gốc `upstream/main-dist/migration.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-13"></a>`87` | Sao chép tệp đồng bộ | [profile_data.go:436](../profile_data.go#L436) `copyProfileTree`, [profile_data.go:445](../profile_data.go#L445) `copyProfileTree` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles` | So sánh thao tác sao chép tệp khi chuyển thư mục. Go loại tệp quản lý chung và profile khác. |

## `study/main/migration/index.js`

File gốc `upstream/main-dist/migration.js`.

**Đã đọc hết JS** · Chỉ chuyển tiếp đầu vào đến kAtO.js. Phần thực thi của kAtO vẫn cần rà riêng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-2"></a>`1` | Điểm vào bộ chuyển dữ liệu | [main.go:159](../main.go#L159) `main`, [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Module đầu vào của gói migration chuyển điều khiển sang kAtO.js. Go xác định thư mục theo profile trước khi mở kho. |

## `study/main/migration/kAtO.js`

File gốc `upstream/main-dist/migration.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-3"></a>`165` | Ghi kết quả di chuyển dữ liệu | [profile_data.go:517](../profile_data.go#L517) `migrateProfileData`, [profile_data.go:286](../profile_data.go#L286) `writeProfileRegistry` | — | [profile_migration_test.go:296](../profile_migration_test.go#L296) `TestProfileConcurrentRegistryUpdates` | Bản gốc ghi trạng thái và số lần di chuyển. Go cập nhật đăng ký profile sau khi bản sao đích hoàn tất. |
| <a id="migration-4"></a>`212` | Điều kiện áp dụng đổi nơi lưu | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir`, [profile_data.go:627](../profile_data.go#L627) `saveProfileDataDir` | — | [profile_migration_test.go:284](../profile_migration_test.go#L284) `TestProfileMoveDoesNotScheduleIgnoredOverride` | JS bỏ qua nếu đã di chuyển hoặc không còn nguồn cũ. Go chỉ chạy khi đã lưu yêu cầu đổi thư mục và ứng dụng mở lại. |
| <a id="migration-5"></a>`262` | Đổi tên và sao chép giữa hai ổ đĩa | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData`, [profile_data.go:504](../profile_data.go#L504) `migrateProfileData` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | JS ưu tiên đổi tên rồi mới sao chép. Go dùng thư mục tạm trên ổ đích và giữ nguồn cũ để người dùng có thể kiểm tra dữ liệu. |
| <a id="migration-6"></a>`281` | Bản sao dang dở | [profile_data.go:513](../profile_data.go#L513) `migrateProfileData`, [profile_data.go:543](../profile_data.go#L543) `migrateProfileData` | — | [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart` | Đối chiếu nhánh dọn bản sao lỗi. Go chỉ dọn thư mục tạm vừa tạo cho lượt chuyển. |
| <a id="migration-7"></a>`334` | Thử lại khi không thể chuyển dữ liệu | [profile_data.go:564](../profile_data.go#L564) `resolveProfileDir` | — | [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart` | PC có bộ đếm số lần. Go mở lại kho cũ và giữ cấu hình để thử lại khi khởi động. |

## `study/main/migration/ngh0.js`

File gốc `upstream/main-dist/migration.js`.

**Đã đọc hết JS** · Bốn giá trị cố định cho phiên bản, cờ sao lưu và tên hai thư mục dữ liệu.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-11"></a>`4` | Tên thư mục ứng dụng qua các phiên bản | [profile_data.go:70](../profile_data.go#L70) `defaultAppDir`, [profile_data.go:256](../profile_data.go#L256) `profileRegistryPath` | — | [profile_migration_test.go:201](../profile_migration_test.go#L201) `TestProfileMoveDefaultExcludesOtherProfiles` | Tên thư mục gốc và cũ của PC được định nghĩa riêng. Go tách thư mục người dùng và cấu hình quản lý profile của chính ứng dụng. |

## `study/main/migration/oEcY.js`

File gốc `upstream/main-dist/migration.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="migration-8"></a>`32` | Đổi tên thư mục của bản cũ | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Đây là đường nâng cấp thư mục cũ của Electron. Thao tác chọn thư mục profile ở Go phục vụ mục đích khác. |

## `study/pc-26.12.20/bootstrap.js`

**Đã đọc hết JS** · Kiểm tra điều kiện khởi động, ghi mốc, chuyển thư mục và chọn cửa sổ chính hoặc rút gọn theo khóa phiên. Các module được nạp có hàng riêng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-2"></a>`14` | Chuyển dữ liệu lúc khởi động | [main.go:183](../main.go#L183) `main`, [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Môi trường desktop chạy migration trước cửa sổ chính. Go chuyển dữ liệu theo thiết lập profile lúc mở lại. |
| <a id="runtime-3"></a>`27` | Một tiến trình cho mỗi thư mục dữ liệu | [main.go:160](../main.go#L160) `main`, [single_instance_windows.go:73](../single_instance_windows.go#L73) `acquireProfileInstance`, [single_instance_linux.go:54](../single_instance_linux.go#L54) `acquireProfileInstance` | — | [profile_migration_test.go:124](../profile_migration_test.go#L124) `TestProfileInstanceNamesFollowDataDir` | JS xin khóa trước khi vào app. Go cho phép nhiều profile riêng theo yêu cầu của người dùng. |

## `study/pc-26.12.20/compact-app-pc.pretty.js`

File gốc `study/pc-26.12.20/pc-dist/compact-app-pc.8d29812a9ec1789a3a18.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="controls-25"></a>`1747` | Video · tạo poster từ tệp | [attachment.go:555](../attachment.go#L555) `extractVideoPoster`, [native_video.go:604](../native_video.go#L604) `extractPosterFrame` | — | [av_engine_test.go:347](../av_engine_test.go#L347) `TestMP4RealFFmpegSyntheticAndPoster` | Ở luồng cloud của PC, giới hạn mặc định là 600 × 600 và 30 giây. Luồng gửi tệp Go hiện có giới hạn riêng. Chưa khẳng định giống ở hai luồng. |
| <a id="runtime-33"></a>`2607` | Tra chỉ mục ảnh zCloud | — | — | — | getCloudItem gọi model.get. Điểm tra chỉ mục này chưa đủ để suy ra có một API HTTP cùng tên. |
| <a id="cycle31b-37"></a>`20439` | Tìm tin · ưu tiên ID tin nhắn chính xác | [all_search.go:1055](../all_search.go#L1055) `resolveJumpLocation`, [all_search.go:1095](../all_search.go#L1095) `jumpLoadedMessage`, [chooser.go:185](../chooser.go#L185) `jumpToMessage` | — | [search_jump_identity_test.go:25](../search_jump_identity_test.go#L25) `TestSearchJumpIdentityInLoadedPages`, [search_jump_identity_test.go:313](../search_jump_identity_test.go#L313) `TestSearchJumpResolverFastPath` | Kiểm riêng mã tin chính xác và mã phụ ở nhiều trang. Khi có nhiều bản trùng mã phụ, không tự chọn nhầm tin. |
| <a id="cycle31b-38"></a>`20531` | Tìm tin · hủy kết quả đến muộn sau khi đổi chat | [all_search.go:994](../all_search.go#L994) `messageJumpGuard`, [all_search.go:1015](../all_search.go#L1015) `applyMessageJump`, [history_search.go:325](../history_search.go#L325) `network.pollSearch` | — | [search_jump_identity_test.go:64](../search_jump_identity_test.go#L64) `TestSearchJumpPrivateDelayedResult`, [search_jump_identity_test.go:110](../search_jump_identity_test.go#L110) `TestSearchJumpInChatDelayedResult` | Bỏ ID trống và ngăn phản hồi cũ chèn lịch sử khi thay phiên, đóng cửa sổ, rời rồi vào lại nhóm hoặc thay lựa chọn. |
| <a id="receipts-17"></a>`22776` | Lịch sử · giữ hai tin độc lập có cùng mã thiết bị | [outbox.go:796](../outbox.go#L796) `dedupHistory`, [outbox.go:773](../outbox.go#L773) `historyAcks` | — | [receipt_restore_guard_test.go:91](../receipt_restore_guard_test.go#L91) `TestOutboxHistoryClientIDCannotReplaceIndependentMessages`, [receipt_restore_guard_test.go:128](../receipt_restore_guard_test.go#L128) `TestOutboxHistoryDoesNotConfirmProvisionalOrAmbiguousRows` | Khi có mã máy chủ, so theo mã tin. Chỉ dựa vào mã thiết bị kèm bên gửi và bên nhận khi thiếu mã thích hợp. |
| <a id="sync-120"></a>`24313` | My Documents · xác nhận xóa | [actions.go:3611](../actions.go#L3611) `messageDeleteLabel`, [actions.go:3618](../actions.go#L3618) `confirmMessageDelete` | [service_message.go:900](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L900) `MessageService.Delete` | [leave_review_test.go:123](../leave_review_test.go#L123) `TestMyDocumentsRecallMatchesPCMenu` | Dùng tiêu đề và nút Xóa riêng khi đích là SendToMe. |
| <a id="controls-26"></a>`27056` | Đã xem · xét vùng hiển thị riêng của mỗi cửa sổ | [read_view.go:46](../read_view.go#L46) `presentedChatTop`, [read_view.go:142](../read_view.go#L142) `network.focusedSeenView`, [read_view.go:120](../read_view.go#L120) `network.readPresentedChat`, [read_view.go:33](../read_view.go#L33) `acknowledgeRestoredChatAt` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [read_occlusion_test.go:15](../read_occlusion_test.go#L15) `TestReadOcclusionMatchesThePresentedWindow`, [read_occlusion_test.go:200](../read_occlusion_test.go#L200) `TestReadOcclusionPopoutResizeSDL` | Giao diện PC nhận windowId và convId riêng. Ở Go, một tin bị thanh thông báo che hoàn toàn không được dùng để xóa dấu chưa đọc hay gửi xác nhận. |
| <a id="sync-121"></a>`27326` | My Documents · không thu hồi hàng loạt | [actions.go:3559](../actions.go#L3559) `canRecallMessage` | [client.go:202](https://github.com/kami2k1/zalo-api/blob/main/client.go#L202) `Client.SendToMeID` | [leave_review_test.go:123](../leave_review_test.go#L123) `TestMyDocumentsRecallMatchesPCMenu` | Nút thu hồi nhiều tin loại trừ SendToMe. |
| <a id="sync-2"></a>`28015` | V1 · điện thoại đang bận | [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent`, [transfer_receive.go:448](../transfer_receive.go#L448) `mobileTransferError` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [sync_v1_controls_test.go:20](../sync_v1_controls_test.go#L20) `TestV1ControlsAreCorrelatedToCurrentDeviceAndSession` | Lọc đúng máy và phiên trước khi xử lý user_action. |
| <a id="sync-3"></a>`28022` | V1 · hoạt động và tạm dừng | [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent`, [transfer_receive.go:228](../transfer_receive.go#L228) `PhoneTransferManager.setMobileIdleLocked` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [sync_v1_controls_test.go:20](../sync_v1_controls_test.go#L20) `TestV1ControlsAreCorrelatedToCurrentDeviceAndSession` | Hai trạng thái 1 và 2 của transfer_error không phải lỗi kết thúc. |
| <a id="sync-4"></a>`28031` | V1 · điện thoại báo có gói | [phone_transfer.go:3383](../phone_transfer.go#L3383) `PhoneTransferManager.matchesV1ControlLocked`, [transfer_v1_import.go:33](../transfer_v1_import.go#L33) `parseV1BackupInfo` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [sync_v1_controls_test.go:133](../sync_v1_controls_test.go#L133) `TestV1MatchingInfoQueuesCurrentRunAndConfirms` | Nhận đúng public_key rồi chuyển gói sang hàng đợi. |
| <a id="media-88"></a>`31250` | Ảnh đại diện sticker | [stickers.go:290](../stickers.go#L290) `stickerMeta.staticURL`, [stickers.go:2499](../stickers.go#L2499) `resolveStickerMeta` | [service_sticker.go:101](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L101) `StickerService.GetDetail` | [sticker_suggestion_motion_test.go:185](../sticker_suggestion_motion_test.go#L185) `TestStickerSuggestionResolvesAnimatedPosterAndID` | JS ưu tiên nguồn WebP trước URL thường. |
| <a id="continuity-14"></a>`31253` | Sticker · chuyển từ ảnh xem trước sang ảnh động | [stickers.go:3159](../stickers.go#L3159) `stickerMeta.needsStickerMediaDetail`, [sticker_suggestion.go:552](../sticker_suggestion.go#L552) `drawStickerSuggestionStrip` | — | [sticker_suggestion_recovery_test.go:109](../sticker_suggestion_recovery_test.go#L109) `TestStickerSuggestionSpriteWithoutFrameCountUpgradesSDL` | Kiểm tra lại số khung ngay cả khi đã có đường dẫn ảnh ghép. Bài SDL so điểm ảnh ở hai khung khác nhau. |
| <a id="sync-62"></a>`34986` | Khởi động · tải tin xem trước | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors`, [profiles.go:344](../profiles.go#L344) `preloadWithArchive` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [preview_bootstrap_test.go:11](../preview_bootstrap_test.go#L11) `TestStartupPreviewAppliesPageGroupAndDirectMessagesWithoutOpening`, [preview_refresh_reconnect_test.go:14](../preview_refresh_reconnect_test.go#L14) `TestPreviewReconnectWhileStartupRequestRunsRefreshesUnopenedGroup` | Đọc mốc cục bộ, dùng map rỗng nếu chưa có, rồi lấy danh sách tin cuối. |
| <a id="media-70"></a>`38773` | Tách các mức ảnh trong tin nhắn | [internal/inbox/card.go:603](../internal/inbox/card.go#L603) `photoSources`, [photo_viewer.go:492](../photo_viewer.go#L492) `buildPhotoEntryFromCard` | — | [photo_album_sdl_test.go:319](../photo_album_sdl_test.go#L319) `TestPhotoFallbackFlagAndNestedSources` | Đọc href, hd trong params và thumb. Giữ riêng nguồn thường, HD và gốc. |
| <a id="controls-18"></a>`38783` | Ảnh · tách bản thường và bản gốc | [photo_viewer.go:1786](../photo_viewer.go#L1786) `photoViewer.toggleHD`, [photo_viewer_refresh.go:26](../photo_viewer_refresh.go#L26) `photoViewer.refreshPhotoSources` | — | [photo_viewer_refresh_hd_test.go:18](../photo_viewer_refresh_hd_test.go#L18) `TestPhotoViewerRefreshHDFromStandardFallbackSDL` | Mở ảnh thường thành công không bảo đảm địa chỉ HD còn hiệu lực. Khi bấm HD, tìm lại đúng bản cùng tin và giữ mức phóng to. |
| <a id="viewer-2"></a>`38783` | Ảnh nhận trong hội thoại · chọn chất lượng | [internal/inbox/card.go:619](../internal/inbox/card.go#L619) `photoSources`, [photo_viewer.go:179](../photo_viewer.go#L179) `photoEntry.fetchURL` | — | [photo_timeline_failure_test.go:210](../photo_timeline_failure_test.go#L210) `TestPhotoTimelineOriginalBeforeThumbnail` | Khi đọc tin ảnh, PC lấy params.hd làm nguồn gốc nếu có, sau đó mới đến href. Giữ riêng nguồn thường và ảnh thu nhỏ. |
| <a id="refresh-11"></a>`38803` | Ảnh nhận · giữ ba nguồn riêng khi có URL gốc | [internal/inbox/card.go:603](../internal/inbox/card.go#L603) `photoSources`, [internal/inbox/card.go:621](../internal/inbox/card.go#L621) `photoSources` | — | [internal/inbox/photo_sources_regression_test.go:10](../internal/inbox/photo_sources_regression_test.go#L10) `TestPhotoSourcesKeepStandardAlongsideHDAndOriginal` | Tách href và hd trong params. Khi còn một URL gốc riêng, Go giữ cả ba nguồn cho tin đơn và album. |
| <a id="viewer-3"></a>`38836` | Ảnh vẽ trong cuộc trò chuyện | [internal/inbox/card.go:701](../internal/inbox/card.go#L701) `Extra.Card`, [photo_viewer.go:492](../photo_viewer.go#L492) `buildPhotoEntryFromCard` | — | — | Ảnh vẽ chuyển href sang oriUrl ở nhánh riêng. Không gán quy tắc của video cho ảnh vẽ. |
| <a id="sync-124"></a>`42024` | Nhận diện My Documents | [cloud.go:82](../cloud.go#L82) `cloudOfMeUID`, [cloud.go:93](../cloud.go#L93) `cloudOfMeThreadID`, [cloud.go:101](../cloud.go#L101) `isCloudOfMeThread` | [client.go:202](https://github.com/kami2k1/zalo-api/blob/main/client.go#L202) `Client.SendToMeID` | [phone_transfer_r3_test.go:468](../phone_transfer_r3_test.go#L468) `TestMyDocumentsIdentityRealAvatarAndNeverOA`, [internal/inbox/r3_inbox_test.go:12](../internal/inbox/r3_inbox_test.go#L12) `TestR3InboxMyDocumentsNeverOAAndNoOAPreviewOnArray` | Đối chiếu mã SendToMe của tài khoản thay vì tên hiển thị. |
| <a id="continuity-2"></a>`67843` | Đã xem · hạn tính từ lúc gửi đầu tiên | [seen_retry.go:118](../seen_retry.go#L118) `seenExpiredAt`, [seen_retry.go:208](../seen_retry.go#L208) `network.nextSeenRetry` | [receipt_retry.go:27](https://github.com/kami2k1/zalo-api/blob/main/receipt_retry.go#L27) `ReceiptConfig.SeenRetryWindow` | [seen_retry_guard_test.go:63](../seen_retry_guard_test.go#L63) `TestSeenRetryExcludesUntrustedOrExpiredRecords` | Cộng thời gian bắt đầu với thời hạn cho phép của tài khoản. Go giữ cả hạn riêng của tin có thời gian tự xóa. |
| <a id="continuity-4"></a>`67949` | Đã xem · giới hạn lô và chọn V1 hoặc V2 | [outbound_activity.go:604](../outbound_activity.go#L604) `network.drainActivity`, [outbound_activity.go:735](../outbound_activity.go#L735) `sendReceipts` | [receipt.go:27](https://github.com/kami2k1/zalo-api/blob/main/receipt.go#L27) `Client.ingestReceiptConfig` | [desktop_sync_regression_test.go:161](../desktop_sync_regression_test.go#L161) `TestRestartUnreadAndVisibleGroupSeen`, [seen_retry_test.go:14](../seen_retry_test.go#L14) `TestSeenFailureRecoversAfterSwitchAndRestart` | Mỗi lô giữ tối đa 50 tin. Cờ v1_retry chỉ đổi đường gửi sau lần lỗi, áp dụng riêng cho nhóm và chat cá nhân. |
| <a id="continuity-5"></a>`68077` | Đã xem · hàng đợi theo tài khoản khi mở lại | [seen_retry.go:156](../seen_retry.go#L156) `network.restoreSeenRetries`, [seen_retry.go:123](../seen_retry.go#L123) `network.saveSeenRetries`, [seen_retry.go:90](../seen_retry.go#L90) `network.finishSeenRetries` | — | [seen_retry_test.go:14](../seen_retry_test.go#L14) `TestSeenFailureRecoversAfterSwitchAndRestart`, [seen_retry_guard_test.go:218](../seen_retry_guard_test.go#L218) `TestSeenRetryShutdownAndTerminalResponses` | PC đọc lại danh sách theo người dùng. Go lưu mã và thông tin gửi của tin đã hiển thị trong kho tài khoản, loại bản ghi sai chủ và dọn khi đăng xuất. Không lưu nội dung tin trong hàng đợi. |
| <a id="continuity-6"></a>`68129` | Đã xem · kết nối lại sau khi đã mở tin | [seen_retry.go:184](../seen_retry.go#L184) `network.keepOfflineDisplayed`, [seen_retry.go:275](../seen_retry.go#L275) `network.seenCandidates`, [internal/inbox/unread_receipts.go:181](../internal/inbox/unread_receipts.go#L181) `Store.SeenRetryAllowed` | — | [seen_retry_guard_test.go:156](../seen_retry_guard_test.go#L156) `TestSeenRetryOfflineOnlyAfterPresentation`, [seen_retry_guard_test.go:100](../seen_retry_guard_test.go#L100) `TestSeenRetryChecksMembershipRecallConsentAndLock` | PC chỉ xử lý hàng đợi lúc đã kết nối. Go kiểm tra lại khóa ứng dụng, hội thoại ẩn, thành viên, quyền chia sẻ, dấu xóa và thu hồi trước khi gửi. Tin chưa mở vẫn phải qua bước hiển thị. |
| <a id="sync-115"></a>`69024` | My Documents · điều kiện tải lịch sử | [cloud.go:231](../cloud.go#L231) `isCloudHistorySupported`, [document_history.go:167](../document_history.go#L167) `archive.syncDocumentHistory` | [service_cloud.go:373](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L373) `CloudService.GetRecentV2`, [service_cloud.go:388](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L388) `CloudService.GetOldV2` | [document_history_test.go:11](../document_history_test.go#L11) `TestMyDocumentsReconciliationResumesWithoutDuplicateNotes`, [document_replay_test.go:14](../document_replay_test.go#L14) `TestMyDocumentsHistoryStaysOnOldEndpoint` | JS xét cờ theo hướng cuộn và cấu hình SendToMe. Go chấp nhận SendToMe trực tiếp. |
| <a id="receipts-2"></a>`74512` | Đã xem · tách mã máy chủ và trạng thái đọc trên PC | [internal/inbox/journal.go:73](../internal/inbox/journal.go#L73) `StatusFromWire`, [timeline.go:2204](../timeline.go#L2204) `resolveTimelineDelivery` | — | [read_status_sources_test.go:11](../read_status_sources_test.go#L11) `TestReadStatusCloudAndDeliveryAreDifferent` | MSG_SEEN là 3. Giá trị 4 thuộc MSG_READ ở dòng 74533, không đủ để kết luận phía nhận đã xem. |
| <a id="media-152"></a>`75006` | Mã nguồn thao tác gợi ý GIF | [gif_picker.go:19](../gif_picker.go#L19) `gifSourceSuggestion`, [gif_picker.go:2156](../gif_picker.go#L2156) `submitGIFWithSource`, [gif_picker.go:2177](../gif_picker.go#L2177) `sendGIF` | [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF`, [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | Giá trị 2 được xuất dưới tên SGG_SRC_SUGGESTION tại dòng 74063. |
| <a id="sync-82"></a>`75130` | Lý do không còn nhóm | [group_leave.go:43](../group_leave.go#L43) `missingGroupCode`, [group_leave.go:57](../group_leave.go#L57) `groupAvailability.detachUnavailable` | — | [group_unavailable_test.go:18](../group_unavailable_test.go#L18) `TestUnavailableGroupPreviewNeverLeavesOrDeletes` | Phân biệt nhóm không tồn tại 161 và không còn là thành viên 164. |
| <a id="viewer-4"></a>`84046` | Kích thước vùng xem ảnh V2 | [photo_viewer.go:31](../photo_viewer.go#L31) `viewerHeaderH` | — | [ptv_p6c_test.go:164](../ptv_p6c_test.go#L164) `TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop` | Các hằng được xuất qua 3/Az gồm thanh tiêu đề 32, thanh dưới 56 và ô ảnh nhỏ 88 px. Kích thước để tính vùng ảnh phụ thuộc nơi gọi. |
| <a id="viewer-5"></a>`84054` | Khoảng thu phóng của trình ảnh mặc định | [photo_viewer.go:40](../photo_viewer.go#L40) `viewerMinZoom`, [photo_viewer.go:1947](../photo_viewer.go#L1947) `photoViewer.maxZoom` | — | [media_library_test.go:120](../media_library_test.go#L120) `TestPhotoViewerZoomPanRotateResetAndEsc` | Thành phần mặc định dùng thang từ 1 đến 5. Thành phần có cờ enable_nw_photo_player còn so với kích thước tự nhiên. |
| <a id="continuity-3"></a>`85347` | Đã xem · bộ sinh thời gian chờ | [seen_retry.go:22](../seen_retry.go#L22) `seenRetryDelay`, [outbound_activity.go:566](../outbound_activity.go#L566) `network.consumeReceiptResult` | — | [seen_retry_guard_test.go:247](../seen_retry_guard_test.go#L247) `TestSeenRetryPCSequenceAndExpiry` | Module 338D cộng hai số liền trước. Hàng đợi tại dòng 67846 dùng hệ số 30 giây. Lượt gửi lại đầu tiên vào hàng đợi ngay, các lần lỗi tiếp theo chờ 30, 60, 90, 150 giây. |
| <a id="media-106"></a>`90233` | Lưu vị trí phát khi đổi video | [photo_viewer.go:742](../photo_viewer.go#L742) `photoViewer.startVideo`, [native_video.go:1137](../native_video.go#L1137) `clipPlayer.position` | — | [av_engine_test.go:720](../av_engine_test.go#L720) `TestVideoPlayerSyncPosterSeekAndErrors` | JS lưu thời điểm theo từng tin. Go có vị trí phiên phát, chưa thấy khôi phục theo mã tin sau khi đóng. |
| <a id="media-107"></a>`90271` | Cập nhật tiến độ phát video | [native_video.go:1160](../native_video.go#L1160) `clipPlayer.progress`, [native_video.go:1371](../native_video.go#L1371) `clipPlayer.tickEmbedded`, [photo_viewer.go:2172](../photo_viewer.go#L2172) `photoViewer.drawVideoStage` | — | [av_engine_test.go:720](../av_engine_test.go#L720) `TestVideoPlayerSyncPosterSeekAndErrors` | JS tính phần trăm và tạm dừng ở cuối. Go hiển thị tiến độ trong trình xem. |
| <a id="media-108"></a>`90341` | Phát hoặc tạm dừng video | [native_video.go:1598](../native_video.go#L1598) `clipPlayer.toggle`, [photo_viewer.go:2172](../photo_viewer.go#L2172) `photoViewer.drawVideoStage` | — | [ptv_p6c_test.go:449](../ptv_p6c_test.go#L449) `TestPTVP6CVideoIntegratedInPTVControlsAndUnblockedDuringCall` | Điều khiển trình phát được tích hợp vào trình xem ảnh và video trong Go. |
| <a id="media-109"></a>`98916` | Phát video trực tiếp trong dòng tin | [native_video.go:1327](../native_video.go#L1327) `openClip`, [photo_viewer.go:742](../photo_viewer.go#L742) `photoViewer.startVideo` | — | [ptv_p6c_test.go:449](../ptv_p6c_test.go#L449) `TestPTVP6CVideoIntegratedInPTVControlsAndUnblockedDuringCall` | JS có đầu phát nội tuyến. Nhánh mở clip Go đã đọc chuyển video sang trình xem chung. |
| <a id="media-110"></a>`99032` | Tắt hoặc bật âm thanh video | [native_video.go:1189](../native_video.go#L1189) `clipPlayer.toggleMute`, [photo_viewer.go:2933](../photo_viewer.go#L2933) `photoViewer.handleVideoVolumeAt` | — | [ptv_p6c_test.go:449](../ptv_p6c_test.go#L449) `TestPTVP6CVideoIntegratedInPTVControlsAndUnblockedDuringCall` | Go có điều khiển âm lượng trong trình xem. |
| <a id="media-111"></a>`99038` | Chuyển video sang cửa sổ nổi | [native_video.go:1327](../native_video.go#L1327) `openClip`, [photo_viewer.go:742](../photo_viewer.go#L742) `photoViewer.startVideo` | — | — | JS chuyển cả thời điểm đang phát. Chưa thấy đường chuyển từ video tin nhắn sang cửa sổ nổi như JS. |
| <a id="sync-122"></a>`134358` | My Documents · nhãn thao tác xóa | [actions.go:3611](../actions.go#L3611) `messageDeleteLabel`, [actions.go:4144](../actions.go#L4144) `messageMenu` | [service_message.go:900](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L900) `MessageService.Delete` | [leave_review_test.go:123](../leave_review_test.go#L123) `TestMyDocumentsRecallMatchesPCMenu` | Nhãn Xóa dùng cùng thao tác xóa phía người dùng, không hiện Xóa cho mọi người. |
| <a id="sync-69"></a>`136511` | Tải đánh dấu chưa đọc thủ công | [unread.go:266](../unread.go#L266) `unreadMarks`, [unread.go:599](../unread.go#L599) `network.refreshMarks` | [service_conv.go:112](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L112) `ConvService.GetUnreadMarks` | [unread_test.go:53](../unread_test.go#L53) `TestUnreadMarkSync`, [unread_test.go:96](../unread_test.go#L96) `TestUnreadManualVsIncomingCountAndBadges` | getUnreadMark phục hồi dấu thủ công, khác số tin chưa đọc. |
| <a id="sync-70"></a>`136512` | Thêm đánh dấu chưa đọc | [unread.go:162](../unread.go#L162) `addUnreadMark` | [service_conv.go:126](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L126) `ConvService.AddUnreadMark` | [unread_test.go:53](../unread_test.go#L53) `TestUnreadMarkSync` | Lệnh addUnreadMark dùng cho thao tác chủ động của người dùng. |
| <a id="sync-71"></a>`136513` | Bỏ đánh dấu chưa đọc | [unread.go:176](../unread.go#L176) `removeUnreadMark`, [unread.go:191](../unread.go#L191) `clearManualUnreadWithoutSeen` | [service_conv.go:144](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L144) `ConvService.RemoveUnreadMark` | [unread_test.go:189](../unread_test.go#L189) `TestUnreadClearManualMarkNeverEmitsMarkSeen` | Bỏ dấu riêng không gửi xác nhận đã xem. |
| <a id="cycle31b-21"></a>`136717` | Ghim · phiên bản danh sách theo từng cửa sổ | [shared_board.go:1670](../shared_board.go#L1670) `loadTimelinePins`, [popout_pins.go:63](../popout_pins.go#L63) `pinVersionForWindow`, [popout_pins.go:145](../popout_pins.go#L145) `popoutChatWindow.pollPins` | [service_board.go:70](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L70) `BoardService.ListPins`, [service_board.go:588](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L588) `BoardService.ListFriendBoard` | [popout_pins_test.go:18](../popout_pins_test.go#L18) `TestPopoutPinsMenuUsesChildVersionAndRefreshes`, [popout_pins_test.go:236](../popout_pins_test.go#L236) `TestPopoutPinsIndependentSDL` | Tải bản đầy đủ cho cửa sổ mới. Phiên bản, danh sách và trạng thái rỗng không lấy nhầm từ chat chính. |
| <a id="desktop-88"></a>`136880` | Chuyển cuộc gọi thoại sang video | [calls.go:273](../calls.go#L273) `zaloCallTransport.RequestAudioToVideo` | [service_call.go:434](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L434) `CallService.RequestAudioToVideo` | [r2_call_cam_test.go:521](../r2_call_cam_test.go#L521) `TestR2CallUpgradeToVideoSetsSessionIsVideoAndPLI` | Bảng lệnh có mã 12056. Chưa thấy hàm tạo yêu cầu trong đoạn JS này. |
| <a id="cycle31b-39"></a>`136944` | Tìm từ ghim · tải trang chứa tin khi không lưu lịch sử | [shared_board.go:2485](../shared_board.go#L2485) `jumpBoardMessage`, [shared_board.go:2540](../shared_board.go#L2540) `fetchMissingMessagePage` | [service_cloud.go:438](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L438) `CloudService.FetchRangeV2`, [service_group.go:1014](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1014) `GroupService.GetHistory` | [search_jump_identity_test.go:153](../search_jump_identity_test.go#L153) `TestSearchJumpCloudScopeAndIdentity`, [search_jump_identity_test.go:299](../search_jump_identity_test.go#L299) `TestSearchJumpPrivateCacheBound` | Giữ phạm vi nhóm khi dùng rgetv2, kiểm tra mã tin và đích trước khi ghép trang. Không mở nhầm kết quả từ nhóm khác. |
| <a id="sync-111"></a>`137002` | Tin ghim · tạo ở chat cá nhân | [shared_board.go:1328](../shared_board.go#L1328) `pinBoardMessage` | [board_message.go:111](https://github.com/kami2k1/zalo-api/blob/main/board_message.go#L111) `BoardService.PinDirectMessage`, [service_board.go:570](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L570) `BoardService.CreateFriendBoard` | [pinned_message_parity_test.go:27](../pinned_message_parity_test.go#L27) `TestPinnedMessageBoardTypesAndZeroServerID`, [pinned_message_parity_test.go:107](../pinned_message_parity_test.go#L107) `TestPinnedMessageNonTextUsesPCWireTypes` | friendboard/create khác đường dẫn của nhóm. |
| <a id="sync-112"></a>`137003` | Tin ghim · danh sách chat cá nhân | [shared_board.go:2613](../shared_board.go#L2613) `fetchPinTopics` | [service_board.go:588](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L588) `BoardService.ListFriendBoard` | [pinned_message_parity_test.go:218](../pinned_message_parity_test.go#L218) `TestPinnedMessageOneOnOneControlRefresh`, [view_live_test.go:29](../view_live_test.go#L29) `TestPreloadKeyAndDirectBoard` | friendboard/list lấy bảng ghim cho chat cá nhân. |
| <a id="sync-113"></a>`137004` | Tin ghim · đổi thứ tự cá nhân | [shared_board.go:2728](../shared_board.go#L2728) `executePinMutation` | [service_board.go:607](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L607) `BoardService.ReorderFriendBoard` | [board_calendar_test.go:642](../board_calendar_test.go#L642) `TestPinReorderMultiUnpinAndMissingPageJump` | Dùng friendboard/reorder. |
| <a id="sync-114"></a>`137005` | Tin ghim · bỏ ghim nhiều mục cá nhân | [shared_board.go:2731](../shared_board.go#L2731) `executePinMutation` | [service_board.go:625](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L625) `BoardService.MultiUnpinFriendBoard` | [board_calendar_test.go:642](../board_calendar_test.go#L642) `TestPinReorderMultiUnpinAndMissingPageJump` | Dùng friendboard/multi_unpin. |
| <a id="cycle31b-31"></a>`141597` | Thư viện ảnh · dùng ảnh nhỏ trước khi nâng độ nét | [photo_square_tile.go:19](../photo_square_tile.go#L19) `avatarCache.squarePhotoTile`, [right_panel.go:2241](../right_panel.go#L2241) `libraryTilePreview` | — | [photo_square_tile_test.go:131](../photo_square_tile_test.go#L131) `TestPhotoSquareTilePreferHDAfterSmallThumbnail`, [photo_square_tile_test.go:215](../photo_square_tile_test.go#L215) `TestPhotoSquareTileFailedUpgradeKeepsCachedHD`, [photo_square_tile_test.go:160](../photo_square_tile_test.go#L160) `TestPhotoSquareTileSmallFirstAndOriginal` | Thử ảnh thu nhỏ, HD, thường và ảnh gốc, loại nguồn trùng. Khi nâng cấp lỗi vẫn giữ ảnh tốt đã có trong bộ nhớ. |
| <a id="sync-123"></a>`148922` | Điều kiện thu hồi tin | [actions.go:3559](../actions.go#L3559) `canRecallMessage` | — | [leave_review_test.go:123](../leave_review_test.go#L123) `TestMyDocumentsRecallMatchesPCMenu` | Bản gốc kiểm tra người gửi, loại tin, trạng thái và giới hạn tuổi tin. |
| <a id="viewer-6"></a>`149099` | Giá trị thay thế khi tin thiếu kích thước | [internal/inbox/card.go:714](../internal/inbox/card.go#L714) `Extra.Card`, [photo_viewer_layout.go:21](../photo_viewer_layout.go#L21) `fitViewerImage` | — | — | Hằng 800 được dùng cho chiều không hợp lệ trong hàm đọc tham số ảnh. Đây là kích thước dự phòng, không phải ngưỡng bắt buộc phóng ảnh nhỏ. Go giữ kích thước từ dữ liệu ảnh và tính lại khi vẽ, chưa xác minh cùng giá trị thay thế. |
| <a id="media-112"></a>`154864` | Tạm dừng các video khác khi chọn video mới | [photo_viewer.go:742](../photo_viewer.go#L742) `photoViewer.startVideo` | — | — | JS gửi lệnh dừng cho từng đầu phát khác. Go có trình xem chung, chưa thấy danh sách đầu phát nội tuyến. |
| <a id="controls-15"></a>`155707` | My Documents · so sánh hai tin có mã máy chủ hoặc mã tạm | [document_view_duplicates.go:90](../document_view_duplicates.go#L90) `documentViewAliases`, [document_view_duplicates.go:141](../document_view_duplicates.go#L141) `documentMediaPair`, [outbox.go:747](../outbox.go#L747) `hasHistoryAck` | — | [document_view_duplicates_test.go:76](../document_view_duplicates_test.go#L76) `TestDocumentViewOnlyPromotesUniqueMatchingMedia`, [document_view_duplicates_test.go:26](../document_view_duplicates_test.go#L26) `TestDocumentViewConflictingMediaKeepBoth` | Chỉ gộp hiển thị khi có bản tạm, tác giả và nội dung tệp xác thực. Không dùng mã thiết bị để gộp hai mã thật. |
| <a id="cycle31b-29"></a>`186300` | Ảnh mới · thử lại khi chưa sẵn sàng | [photo_processing.go:24](../photo_processing.go#L24) `processingPhoto`, [photo_processing.go:72](../photo_processing.go#L72) `avatarCache.bindProcessingPhoto`, [photo_processing.go:109](../photo_processing.go#L109) `avatarCache.photoRetryDue` | [image_load_config.go:37](https://github.com/kami2k1/zalo-api/blob/main/image_load_config.go#L37) `Client.ImageLoadConfig` | [photo_processing_test.go:90](../photo_processing_test.go#L90) `TestPhotoProcessingUntilDeadline`, [photo_processing_test.go:134](../photo_processing_test.go#L134) `TestPhotoProcessingNoOffscreenRetry`, [photo_processing_test.go:164](../photo_processing_test.go#L164) `TestPhotoProcessingRecoversSDL` | Chỉ thử lại 404 của ảnh mới còn hiển thị và có mốc gửi tin hợp lệ. Giới hạn số lượt và hạn cuối. Không thử kéo dài đối với 403, 410 hay ảnh cũ hết hạn. |
| <a id="controls-2"></a>`205589` | Khởi động lại · phân biệt mốc thật và tin tạm | [archive_directory.go:38](../archive_directory.go#L38) `storedNames`, [archive_directory.go:141](../archive_directory.go#L141) `archive.loadDirectoryCursors`, [archive_directory.go:213](../archive_directory.go#L213) `archive.repairDirectoryCursor` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [cursor_restart_guard_test.go:13](../cursor_restart_guard_test.go#L13) `TestRestartCursorSkipsProvisionalHead` | PC chỉ đưa dữ liệu hợp lệ từ máy chủ vào bộ đệm. Go kiểm chứng bản ghi trước khi khôi phục mốc, kể cả bộ đệm cũ chỉ có Last. |
| <a id="controls-3"></a>`205615` | F5 · chọn mã để hỏi tin mới sau nhập từ điện thoại | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors`, [profiles.go:203](../profiles.go#L203) `preloadSnapshot.before`, [profiles.go:185](../profiles.go#L185) `archive.serverMessageBefore` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [cursor_restart_guard_test.go:192](../cursor_restart_guard_test.go#L192) `TestRestartCursorF5FillsGapBehindPhoneImport` | Mốc hỏi tin mới là mã tin của hội thoại. Để tải thêm trang lịch sử, dùng globalMsgId của dòng hợp lệ. Không dùng mã tạm để bỏ qua nhóm. |
| <a id="media-47"></a>`215245` | Tải ảnh zCloud theo nhóm hoặc cá nhân | — | [service_file.go:167](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L167) `FileService.UploadPhotoZCloud` | — | Core có lệnh 12672 và 12671. Chưa thấy nhánh gọi tương ứng trong sendAttachment. |
| <a id="media-48"></a>`215251` | Bật đầu tải ảnh mới theo thiết lập | [attachment.go:495](../attachment.go#L495) `sendAttachment` | [service_file.go:336](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L336) `FileService.SendPhoto`, [service_file.go:163](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L163) `FileService.UploadPhoto` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Go dùng nhánh chunkedPhoto. Cần đối chiếu cờ chọn đầu tải theo tài khoản. |
| <a id="media-49"></a>`215261` | Tải ảnh gốc lên máy chủ | [attachment.go:473](../attachment.go#L473) `sendAttachment` | [service_file.go:171](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L171) `FileService.UploadPhotoOriginal` | [composer_photo_quality_test.go:130](../composer_photo_quality_test.go#L130) `TestAttachmentHDPreservesPhoto` | Ảnh HD được tải trước, sau đó gửi thông tin ảnh. |
| <a id="media-50"></a>`215267` | Tải ảnh sản phẩm | [catalog.go:1276](../catalog.go#L1276) `uploadCatalogPicture`, [quick_msg_template_photo.go:40](../quick_msg_template_photo.go#L40) `prepareQuickMsgPhoto` | [service_catalog.go:279](https://github.com/kami2k1/zalo-api/blob/main/service_catalog.go#L279) `CatalogService.UploadProductPhoto` | [business_tools_test.go:805](../business_tools_test.go#L805) `TestCatalogProductCRUDPhotoUploadAndReorder` | Đầu tải công khai ảnh sản phẩm cũng được dùng để chuẩn bị mẫu trả lời nhanh. |
| <a id="media-51"></a>`215278` | Tải tệp bất đồng bộ | [attachment.go:502](../attachment.go#L502) `sendAttachment` | [service_file.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L499) `FileService.UploadAsyncChunk`, [service_file.go:503](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L503) `FileService.uploadChunks` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Tách lệnh 13000 cho nhóm và 11776 cho cá nhân. |
| <a id="media-52"></a>`215287` | Tải phần video | [attachment.go:442](../attachment.go#L442) `sendAttachment` | [service_file.go:667](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L667) `FileService.UploadVideo`, [service_file.go:671](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L671) `FileService.SendVideo` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Go tải tệp video trước khi gửi metadata. Test kiểm chuỗi tải của tin cá nhân. |
| <a id="media-53"></a>`215296` | Tải ảnh bìa video | [attachment.go:555](../attachment.go#L555) `extractVideoPoster`, [attachment.go:442](../attachment.go#L442) `sendAttachment` | [service_file.go:773](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L773) `FileService.UploadVideoThumb` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Nếu thiếu ảnh bìa và có tệp, Go thử lấy một khung hình từ video. |
| <a id="receipts-3"></a>`230208` | Lịch sử nhóm · dữ liệu từ máy chủ có cờ đã đọc cục bộ | [cloud.go:280](../cloud.go#L280) `convertCloudPage`, [internal/inbox/journal.go:73](../internal/inbox/journal.go#L73) `StatusFromWire` | — | [read_status_sources_test.go:11](../read_status_sources_test.go#L11) `TestReadStatusCloudAndDeliveryAreDifferent` | Tin lịch sử có thể được gán MSG_READ tại PC. Không dùng cờ này làm xác nhận từ người khác. |
| <a id="controls-8"></a>`230218` | Lịch sử · không hiển thị lệnh xóa và thu hồi | [cloud.go:280](../cloud.go#L280) `convertCloudPage`, [sync.go:384](../sync.go#L384) `decodeHistory`, [internal/inbox/inbox.go:1896](../internal/inbox/inbox.go#L1896) `Store.ingest` | [model/history_control.go:12](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L12) `MsgType.IsHistoryControl` | [message_control_test.go:12](../message_control_test.go#L12) `TestHistoryControlDeleteIsNotContent`, [model/history_control_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/model/history_control_test.go#L8) `TestHistoryControlKeepsDisplayableDeletionAndArrayScope` | Trang thông thường loại chat.delete và chat.undo, vẫn có thể có giao diện cho chat.delete.everyone. Một trang chỉ có lệnh vẫn phải chuyển được sang trang sau. |
| <a id="cycle31b-44"></a>`234074` | Thẻ Zinstant · công cụ quản trị nhóm | [message_cards_rich.go:3517](../message_cards_rich.go#L3517) `zinstantClick` | — | [zinstant_pc_actions_test.go:86](../zinstant_pc_actions_test.go#L86) `TestZinstantPCGroupActionScope` | Hành động quản trị đi tới cài đặt nhóm, không mở nhầm hộp chọn thành viên ở cửa sổ khác. |
| <a id="cycle31b-25"></a>`234139` | Cuộn lịch sử · khôi phục trang khi vùng nhớ đã ghi đè | [paging.go:70](../paging.go#L70) `repairEvictedHead`, [popout_chat.go:660](../popout_chat.go#L660) `popoutChatWindow.applyArchiveWindow`, [internal/inbox/journal.go:480](../internal/inbox/journal.go#L480) `journal.pageBoundary` | — | [paging_live_gap_test.go:124](../paging_live_gap_test.go#L124) `TestPagingLiveGapAfterRAMWrap`, [paging_live_gap_test.go:251](../paging_live_gap_test.go#L251) `TestPagingLiveGapBoundedAcrossArchiveEdges` | Khi vùng nhớ vòng đã ghi đè tin ở ranh giới, bổ sung trang từ kho trên luồng nền. Giới hạn vùng nhớ là lựa chọn của Go. |
| <a id="media-156"></a>`235741` | Gửi Guggy dưới dạng ảnh khi có quyền | — | — | — | JS kiểm bật tính năng rồi gửi ảnh từ normal.url. Chưa có nhánh bật và gửi tương ứng trong Go. |
| <a id="media-81"></a>`248669` | Xử lý yêu cầu tự tải sau đồng bộ | [transfer_completion.go:40](../transfer_completion.go#L40) `network.refreshTransferredHistory`, [image_prefetch.go:135](../image_prefetch.go#L135) `avatarCache.tickImagePrefetch` | — | — | JS xử lý danh sách khi bật cờ. Go làm mới lịch sử, chưa thấy tự tải riêng theo danh sách. |
| <a id="sync-52"></a>`248669` | Tải media sau chuyển dữ liệu | — | — | — | Chỉ xử lý danh sách nếu cờ auto_download_media_transfered bật. Chưa thấy nhánh đọc cờ này trong Go. |
| <a id="sync-55"></a>`248676` | Theo dõi cửa sổ lấy tiêu điểm | [read_view.go:63](../read_view.go#L63) `network.focusedReadView`, [read_view.go:120](../read_view.go#L120) `network.readPresentedChat` | — | [read_view_test.go:22](../read_view_test.go#L22) `TestReadOnlyAfterFocusedPresentation`, [read_view_test.go:178](../read_view_test.go#L178) `TestRestoredChatWaitsForUserInteractionBeforeSeen`, [read_view_overlay_test.go:157](../read_view_overlay_test.go#L157) `TestReadViewUnseenBehindOutgoingSDL` | Sự kiện focus chỉ là một điều kiện để đối chiếu khi đánh dấu đã xem. |
| <a id="desktop-89"></a>`251774` | Quyết định phát âm báo tin đến | [desktop.go:1943](../desktop.go#L1943) `desktopManager.tick`, [desktop.go:1952](../desktop.go#L1952) `desktopManager.tick` | — | [notif_render_test.go:275](../notif_render_test.go#L275) `TestNotifTriggerSelectedChatAppLockStrangerAndZeroLeak` | JS xét bật tiếng, trạng thái cuộc trò chuyện và khóa ứng dụng. |
| <a id="desktop-90"></a>`251785` | Ngoại lệ nhắc tên và nhắc hẹn khi tắt thông báo | [desktop.go:1534](../desktop.go#L1534) `desktopManager.canEmitNotification`, [desktop.go:1625](../desktop.go#L1625) `desktopManager.buildNotificationFromAlert` | — | [notif_render_test.go:580](../notif_render_test.go#L580) `TestNotifMentionAllRespondedStrangerHideNameNoPowerShellAndConcurrency` | JS có nhánh ngoại lệ cho hội thoại tắt thông báo. Đường canEmitNotification của Go chặn khi hội thoại tắt thông báo. |
| <a id="continuity-19"></a>`254790` | Chia sẻ · vùng đóng nằm trên thanh tiêu đề | [window_caption_forward.go:10](../window_caption_forward.go#L10) `forwardCaptionOverlap`, [forward_dialog_ui.go:119](../forward_dialog_ui.go#L119) `forwardDialog.draw`, [runtime_perf.go:796](../runtime_perf.go#L796) `classifyWindowHitTest` | — | [window_caption_cycle_test.go:43](../window_caption_cycle_test.go#L43) `TestPopoutShareCloseOverCaption`, [window_caption_cycle_test.go:110](../window_caption_cycle_test.go#L110) `TestMainForwardOverlayDrawnAboveCaptionSDL` | PC gắn hộp chia sẻ theo cửa sổ. Vùng bị hộp che nhận click và chặn thao tác kéo cửa sổ. Bấm đóng chỉ đóng hộp tương ứng. |
| <a id="continuity-33"></a>`267617` | Rời nhóm · chọn người nhận quyền ở trang sau | [group_leave.go:160](../group_leave.go#L160) `departurePage`, [group_leave.go:177](../group_leave.go#L177) `departureGroupInfo`, [group_admin.go:1668](../group_admin.go#L1668) `transferGroupOwner` | — | [group_leave_pages_test.go:10](../group_leave_pages_test.go#L10) `TestLeaveOwnerPagedSuccessorAndRevalidation` | PC tải tiếp theo cờ còn thành viên. Khi gặp mã 112, yêu cầu đọc tối đa ba lần mỗi trang. Go kiểm tra lại chủ nhóm và người nhận trước khi gửi yêu cầu chuyển quyền. |
| <a id="sync-83"></a>`268118` | Thông tin nhóm trả 161 hoặc 164 | [group_leave.go:43](../group_leave.go#L43) `missingGroupCode`, [group_leave.go:57](../group_leave.go#L57) `groupAvailability.detachUnavailable`, [group_leave.go:100](../group_leave.go#L100) `network.verifyMissingPreviews` | [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [group_unavailable_test.go:18](../group_unavailable_test.go#L18) `TestUnavailableGroupPreviewNeverLeavesOrDeletes`, [group_unavailable_test.go:79](../group_unavailable_test.go#L79) `TestUnavailableGroupStartupChecksMissingPreviewOnly` | Bản gốc dọn hội thoại khỏi danh sách khi máy chủ xác nhận nhóm không còn truy cập được. |
| <a id="sync-84"></a>`268149` | Đối chiếu nhóm bị thiếu | [group_leave.go:81](../group_leave.go#L81) `network.verifyRestoredGroups`, [group_leave.go:100](../group_leave.go#L100) `network.verifyMissingPreviews` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [group_unavailable_test.go:169](../group_unavailable_test.go#L169) `TestUnavailableGroupNameLookupDoesNotGateMembership`, [group_unavailable_test.go:219](../group_unavailable_test.go#L219) `TestUnavailableGroupArrivesAfterDirectoryScan` | Đối chiếu kết quả nhóm đã lấy, tránh dùng riêng lỗi tải tên để kết luận rời nhóm. |
| <a id="sync-85"></a>`268775` | Nhận sự kiện rời nhóm | [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture`, [group_leave.go:57](../group_leave.go#L57) `groupAvailability.detachUnavailable` | — | [leave_review_test.go:97](../leave_review_test.go#L97) `TestLeaveEventUsesSameSafeSelectionAndIgnoresDuplicate`, [leave_review_test.go:193](../leave_review_test.go#L193) `TestLeftGroupCannotReopenFromAnOldSearchOrPopout` | Bỏ mục nhóm và phát tín hiệu cập nhật hội thoại. |
| <a id="sync-86"></a>`269022` | Đồng bộ danh sách nhóm đã gỡ | [group_leave.go:81](../group_leave.go#L81) `network.verifyRestoredGroups`, [group_leave.go:100](../group_leave.go#L100) `network.verifyMissingPreviews` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [group_unavailable_test.go:79](../group_unavailable_test.go#L79) `TestUnavailableGroupStartupChecksMissingPreviewOnly`, [group_unavailable_test.go:219](../group_unavailable_test.go#L219) `TestUnavailableGroupArrivesAfterDirectoryScan` | JS xử lý riêng removedsGroup, Go có nhánh xác minh sau khôi phục. |
| <a id="sync-87"></a>`269157` | Dọn hội thoại sau khi rời | [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture` | — | [leave_review_test.go:28](../leave_review_test.go#L28) `TestLeaveSelectedGroupSkipsHiddenReplacement`, [leave_review_test.go:58](../leave_review_test.go#L58) `TestLeaveLastAccessibleGroupClearsPaneAndKeepsHistory`, [leave_review_test.go:85](../leave_review_test.go#L85) `TestLeaveOtherGroupDoesNotChangeCurrentConversation` | Bản gốc chuyển lý do và cờ rời im lặng cho thao tác dọn hội thoại. Go xử lý trạng thái rời riêng. |
| <a id="cycle31b-30"></a>`287397` | Trình ảnh · phục hồi đúng phiên bản còn thiếu | [photo_processing.go:120](../photo_processing.go#L120) `photoViewer.scheduleProcessing`, [photo_processing.go:147](../photo_processing.go#L147) `photoViewer.pollProcessing` | [image_load_config.go:37](https://github.com/kami2k1/zalo-api/blob/main/image_load_config.go#L37) `Client.ImageLoadConfig` | [photo_processing_test.go:229](../photo_processing_test.go#L229) `TestPhotoProcessingViewerRetriesOnlyMissingRendition`, [photo_processing_test.go:293](../photo_processing_test.go#L293) `TestPhotoProcessingViewerRecoversSDL` | Không giữ luồng tải trong lúc chờ, không hạ chất lượng ảnh khác đã đọc thành công. Trình ảnh kiểm tra lại mục đang chọn khi đến hạn. |
| <a id="desktop-91"></a>`291359` | Vẽ huy hiệu chưa đọc và yêu cầu nháy | [desktop.go:1127](../desktop.go#L1127) `desktopManager.syncUnreadBadge`, [desktop.go:788](../desktop.go#L788) `sdlWindowHost.Flash` | — | [desktop_test.go:475](../desktop_test.go#L475) `TestTrayUnreadBadgeFlashAndPrivacy` | Renderer gửi số chưa đọc và biểu tượng, Go cập nhật theo trạng thái khay. |
| <a id="media-78"></a>`318383` | Phân biệt ảnh hết hạn với nguồn lỗi | [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [media_library_test.go:295](../media_library_test.go#L295) `TestPhotoViewerSafeGuardsAndExpiredHTTP` | JS còn hỏi trạng thái để xác nhận hết hạn. Go kiểm nguồn và lỗi HTTP tương ứng. |
| <a id="viewer-7"></a>`318472` | Kích thước tự động của ảnh thiếu thông tin | [photo_viewer.go:984](../photo_viewer.go#L984) `photoViewer.setPixels`, [photo_viewer_layout.go:21](../photo_viewer_layout.go#L21) `fitViewerImage` | — | [profiles_test.go:764](../profiles_test.go#L764) `TestDecodePreviewAcceptsRealChatPhotoDimensions` | Kiểm tra độc lập từng chiều khi giá trị không hợp lệ và chuyển sang tự tính. Dữ liệu ảnh tải thành công có thể cho biết kích thước thật. |
| <a id="viewer-8"></a>`318682` | Biểu tượng thử tải lại trên ảnh | [photo_viewer_layout.go:48](../photo_viewer_layout.go#L48) `photoViewer.drawPhotoFailure`, [photo_viewer.go:3576](../photo_viewer.go#L3576) `photoViewerHover` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Điểm thử lại dùng biểu tượng tải xuống và chú thích STR_RETRY. Không tìm thấy menu riêng cho thao tác này trong thành phần lỗi. |
| <a id="viewer-9"></a>`318779` | Bấm biểu tượng lỗi để tải lại ảnh | [photo_viewer.go:3161](../photo_viewer.go#L3161) `photoViewer.click` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Trình xử lý chỉ gọi reload khi thành phần cha cho phép thử lại bằng nhấp chuột. Sau đó gọi hàm điều khiển sự kiện của giao diện. |
| <a id="continuity-9"></a>`318792` | Ảnh · còn nguồn có thể thử lại sau khi mất mạng | [photo_preview_cache.go:204](../photo_preview_cache.go#L204) `photoFailurePriority`, [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_timeline_failure_test.go:25](../photo_timeline_failure_test.go#L25) `TestPhotoMixedFailuresShowTransientSource`, [photo_viewer_failure_test.go:130](../photo_viewer_failure_test.go#L130) `TestPhotoViewerMixedFailuresKeepRecovery` | PC phân biệt lỗi mạng và ảnh hết hạn. Go giữ khả năng thử lại nếu một nguồn lỗi tạm thời và nguồn khác trả 404 hoặc 410. Chưa kết luận PC xếp mọi tổ hợp mã theo cùng thứ tự. |
| <a id="viewer-10"></a>`318792` | Đăng ký thử lại khi có mạng | [sync.go:2057](../sync.go#L2057) `network.drainEvents`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_parity_test.go:147](../photo_viewer_parity_test.go#L147) `TestViewerReconnectOnlyRetriesCurrentNetworkError` | PC chờ theo mã ảnh và vùng xem. Go thử lại ảnh đang mở khi kết nối được khôi phục, bỏ qua HTTP 403, 404 và 410. |
| <a id="viewer-11"></a>`318811` | Các lỗi cho phép bấm thử lại | [photo_viewer_layout.go:39](../photo_viewer_layout.go#L39) `photoViewer.retryTarget`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Nguồn trống, lỗi nguồn, lỗi mạng và lỗi chưa phân loại có vùng bấm thử lại. Tin hết hạn đi qua nhánh hiển thị riêng. |
| <a id="media-79"></a>`318817` | Nhấn vào ảnh lỗi để thử lại | [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Cần phân biệt kiểm thử trong trình xem với nút tại dòng tin. |
| <a id="viewer-12"></a>`319103` | Thử lại trong đúng vùng ảnh | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Đặt lại lỗi theo cặp mã ảnh và vùng xem, rồi yêu cầu tải lại nguồn hiện tại. Không phát sinh yêu cầu từ mỗi lần vẽ. |
| <a id="viewer-13"></a>`319121` | Ẩn ảnh thu nhỏ trong trình xem lớn | [photo_viewer.go:2534](../photo_viewer.go#L2534) `photoViewer.draw` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Cờ noPreviewThumb chặn lớp ảnh tạm của loader. Ảnh nhỏ có trong cache không tự trở thành ảnh lớn đã tải thành công. |
| <a id="viewer-14"></a>`319144` | Trạng thái tải thất bại trong trình xem | [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed`, [photo_viewer_layout.go:48](../photo_viewer_layout.go#L48) `photoViewer.drawPhotoFailure` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Loader trên PC chỉ hiển thị thành phần báo lỗi khi có failure. Cần phân biệt với lần đổi độ phân giải thất bại khi ảnh chính trước đó vẫn hợp lệ. |
| <a id="continuity-10"></a>`319707` | Ảnh · nhận nguồn mới cho cùng một tin | [photo_viewer_refresh.go:12](../photo_viewer_refresh.go#L12) `sameViewerPhotoRecord`, [photo_viewer_refresh.go:26](../photo_viewer_refresh.go#L26) `photoViewer.refreshPhotoSources` | — | [photo_viewer_refresh_test.go:16](../photo_viewer_refresh_test.go#L16) `TestPhotoViewerRefreshDoesNotDuplicateRailEntry`, [photo_viewer_refresh_test.go:32](../photo_viewer_refresh_test.go#L32) `TestPhotoViewerRetryUsesCurrentMessageMetadata` | Nguồn thay đổi có thể kích hoạt tải lại. Go so đúng hội thoại, tin và mục ảnh để giữ vị trí, tránh thêm bản trùng khi địa chỉ thay đổi. |
| <a id="viewer-15"></a>`320514` | Vừa khung khi mở hoặc xoay ảnh | [photo_viewer_layout.go:21](../photo_viewer_layout.go#L21) `fitViewerImage`, [photo_viewer.go:2658](../photo_viewer.go#L2658) `photoViewer.draw` | — | [photo_viewer_parity_test.go:93](../photo_viewer_parity_test.go#L93) `TestViewerNoImplicitUpscaleSDL`, [photo_quality_live_test.go:23](../photo_quality_live_test.go#L23) `TestLivePhotoQualityReadOnly` | Đổi chiều theo hướng xoay trước khi tính tỉ lệ. Nếu vừa khung thì giữ nguyên, nếu vượt thì thu theo cạnh giới hạn và làm tròn. |
| <a id="viewer-16"></a>`320573` | Lăn chuột trong cửa sổ ảnh | [photo_viewer.go:3357](../photo_viewer.go#L3357) `photoViewerWheel`, [photo_viewer.go:1966](../photo_viewer.go#L1966) `photoViewer.scale` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Phân biệt thao tác kéo trên bàn di với thu phóng. Không phóng ảnh khi đang báo lỗi hay ở nhánh video. |
| <a id="viewer-17"></a>`320760` | Giãn thời gian trước khi hiện vòng tải | [photo_viewer_layout.go:33](../photo_viewer_layout.go#L33) `photoViewer.loadingIndicator`, [runtime_perf.go:353](../runtime_perf.go#L353) `nextDeadline` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Chờ theo viewfull_loading_timeout trước khi hiện vòng xoay. Khi tải xong hoặc lỗi, hủy các bộ đếm liên quan. |
| <a id="viewer-18"></a>`320775` | Thời hạn tải ở trình ảnh mặc định | [photo_viewer_layout.go:11](../photo_viewer_layout.go#L11) `viewerLoadTimeout`, [photo_viewer.go:1507](../photo_viewer.go#L1507) `pollPhotoLocked` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Hết 30 giây mà ảnh chưa sẵn sàng, nhánh đang chờ báo lỗi và tắt trạng thái tải. Không phải thời hạn của đồng bộ tin nhắn. |
| <a id="viewer-19"></a>`320819` | Hiển thị trọn ảnh theo tỉ lệ | [photo_viewer_layout.go:21](../photo_viewer_layout.go#L21) `fitViewerImage`, [photo_viewer.go:2658](../photo_viewer.go#L2658) `photoViewer.draw` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Ảnh chính dùng contain, căn giữa và giới hạn theo hai chiều khung. Đây là đường hiển thị riêng với ảnh vuông ở dải bên. |
| <a id="continuity-11"></a>`320843` | Ảnh · kiểm tra ảnh gốc đã có trước khi báo lỗi | [photo_viewer.go:872](../photo_viewer.go#L872) `photoViewer.startPhotoRequest`, [photo_viewer.go:1408](../photo_viewer.go#L1408) `viewerFetchResult.withFallback` | — | [photo_viewer_failure_test.go:224](../photo_viewer_failure_test.go#L224) `TestPhotoViewerUsesCachedOriginalAfterOtherSourcesFailSDL` | Ảnh gốc và các mức thu nhỏ có nguồn riêng. Bài SDL xác nhận có thể mở lại bản gốc trong bộ nhớ khi hai nguồn nhỏ đã lỗi, không gọi HTTP. |
| <a id="controls-19"></a>`320843` | Ảnh · chọn lại nguồn khi nâng chất lượng | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch`, [photo_viewer_refresh.go:12](../photo_viewer_refresh.go#L12) `sameViewerPhotoRecord` | — | [photo_viewer_refresh_hd_test.go:136](../photo_viewer_refresh_hd_test.go#L136) `TestPhotoViewerRefreshHDAttributionAndFailure` | Không coi thumbnail mới là địa chỉ HD mới. Giữ pixel hiện có nếu nâng chất lượng bị lỗi, không lấy ảnh khác cuộc trò chuyện. |
| <a id="viewer-20"></a>`320843` | Nguồn ảnh lớn của trình mặc định | [photo_viewer.go:179](../photo_viewer.go#L179) `photoEntry.fetchURL`, [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch` | — | [photo_viewer_failure_test.go:108](../photo_viewer_failure_test.go#L108) `TestPhotoViewerFailureFallbackDoesNotDuplicateOrMaskRetry` | Với tin nhắn, nguồn được truyền vào là oriUrl đã chuẩn hóa. cloudUrl chỉ được chọn khi mở từ công cụ quản lý zCloud và có đường dẫn phù hợp. |
| <a id="viewer-21"></a>`320857` | Đường dẫn cục bộ và khôi phục ảnh gốc | [photo_viewer.go:1808](../photo_viewer.go#L1808) `viewerDownloadedPath`, [photo_saved_index.go:159](../photo_saved_index.go#L159) `savedPhotoCache.availability` | — | [photo_saved_index_test.go:49](../photo_saved_index_test.go#L49) `TestSavedPhotoIndexReopen` | JS truyền nguồn ảnh, cách tìm tệp cục bộ và thông tin tạo lại ảnh. Go có chỉ mục ảnh người dùng đã lưu, chưa xác nhận tương đương toàn bộ cache của PC. |
| <a id="viewer-22"></a>`320887` | Khung xoay và dịch ảnh | [photo_viewer.go:1993](../photo_viewer.go#L1993) `photoViewer.rotateBy`, [photo_viewer.go:2658](../photo_viewer.go#L2658) `photoViewer.draw` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Phép dịch và thu phóng đặt trên khung ngoài. Kích thước khung xoay được tính độc lập. MaxRotateWidth 1024 không phải giới hạn về độ phân giải nguồn. |
| <a id="controls-20"></a>`320940` | Ảnh · hủy tải HD và giữ ảnh hiện tại | [photo_viewer.go:1786](../photo_viewer.go#L1786) `photoViewer.toggleHD`, [photo_viewer_refresh.go:26](../photo_viewer_refresh.go#L26) `photoViewer.refreshPhotoSources` | — | [photo_viewer_refresh_hd_test.go:87](../photo_viewer_refresh_hd_test.go#L87) `TestPhotoViewerRefreshHDCancelKeepsVisiblePixels` | Bản PC chọn nguồn theo chế độ xem ảnh. Bài thử SDL kiểm tra khi đổi về thường trước khi phiên tải HD hoàn tất. |
| <a id="viewer-23"></a>`320940` | MediaViewer V2 · nguồn trong cửa sổ chính | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch`, [photo_viewer.go:2534](../photo_viewer.go#L2534) `photoViewer.draw` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Đường JU13.e mặc định dùng IMAGE_VIEWER, tự thử khi có mạng và bỏ lớp ảnh xem trước. Ảnh lỗi có thể bấm tải lại. |
| <a id="viewer-24"></a>`320954` | MediaViewer V2 · khung lỗi có thể bấm lại | [photo_viewer_layout.go:39](../photo_viewer_layout.go#L39) `photoViewer.retryTarget`, [photo_viewer.go:3161](../photo_viewer.go#L3161) `photoViewer.click` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Khung lỗi có kích thước tối thiểu 200 × 200 px. Phần nhận thao tác thử lại nằm ở biểu tượng con. Ảnh hết hạn có cách hiển thị riêng. |
| <a id="viewer-25"></a>`321017` | Phân biệt ảnh và áp phích video ở dải bên | [photo_viewer.go:1099](../photo_viewer.go#L1099) `photoViewer.railPreview` | — | [photo_viewer_regression_test.go:225](../photo_viewer_regression_test.go#L225) `TestVideoPosterIsNotDownloadableMovie` | Phân loại theo loại tin hoặc loại phụ video. Dải bên có nguồn riêng cho áp phích video. |
| <a id="viewer-26"></a>`321095` | Dải ảnh bên · chọn nguồn ô vuông | [photo_viewer.go:1099](../photo_viewer.go#L1099) `photoViewer.railPreview` | — | [photo_album_sdl_test.go:224](../photo_album_sdl_test.go#L224) `TestPhotoViewerRailReusesCachedOrPendingSource` | Video dùng thumbUrl, ảnh dùng oriUrl cùng cấu hình tạo ảnh thu nhỏ. Go còn ưu tiên ảnh đã giải mã để hạn chế tải trùng. |
| <a id="viewer-27"></a>`321150` | Dải ảnh bên · chọn ảnh bị lỗi | [photo_viewer.go:1176](../photo_viewer.go#L1176) `photoViewer.enqueueRailThumb` | — | [photo_viewer_failure_test.go:187](../photo_viewer_failure_test.go#L187) `TestPhotoViewerFailureRailStopsAfterError` | Sau khi chọn, nếu ô ảnh lỗi nguồn thì JS thử lại riêng vùng IMAGE_VIEW_SLIDER. Không dùng chung trạng thái lỗi với ảnh lớn. |
| <a id="viewer-28"></a>`321178` | Cắt ảnh vừa ô ở dải bên | [photo_viewer.go:2770](../photo_viewer.go#L2770) `photoViewer.draw` | — | [photo_square_tile_test.go:34](../photo_square_tile_test.go#L34) `TestPhotoSquareTilePhysicalCrop` | Dải bên sử dụng cover để lấp ô vuông. Không áp dụng cách cắt này khi mở ảnh chính. |
| <a id="refresh-13"></a>`321411` | Kho ảnh · giữ hình tạm đến nguồn cuối | [photo_placeholder.go:32](../photo_placeholder.go#L32) `pendingPhotoPlaceholder`, [right_panel.go:3032](../right_panel.go#L3032) `rightPanelState.drawMediaTile` | — | [photo_placeholder_test.go:59](../photo_placeholder_test.go#L59) `TestPhotoInlinePlaceholderOriginalFallbackSDL` | Ô thư viện có thể dùng hình tạm. Khi nguồn cuối trả lỗi, bỏ hình tạm để người dùng biết ảnh chưa tải được. |
| <a id="viewer-29"></a>`321411` | Kho ảnh và cửa sổ xem ảnh | [photo_viewer.go:2571](../photo_viewer.go#L2571) `photoViewer.draw`, [library.go:383](../library.go#L383) `parseServerMediaItems`, [right_panel.go:3032](../right_panel.go#L3032) `rightPanelState.drawMediaTile` | — | [photo_album_sdl_test.go:250](../photo_album_sdl_test.go#L250) `TestPhotoViewportLibraryOnlySchedulesVisibleTilesSDL`, [photo_placeholder_test.go:59](../photo_placeholder_test.go#L59) `TestPhotoInlinePlaceholderOriginalFallbackSDL` | MEDIA_STORE có thể hiện previewThumb trong lúc nạp. IMAGE_VIEWER dùng tùy chọn khác. |
| <a id="desktop-92"></a>`360771` | Chuyển sự kiện bấm thông báo đến cửa sổ | [desktop.go:1807](../desktop.go#L1807) `desktopManager.queueNotificationClick`, [desktop.go:1826](../desktop.go#L1826) `desktopManager.handleNotificationClick` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Ghép sự kiện theo ID thông báo. |
| <a id="sync-53"></a>`366366` | Nạp cấu hình tải media | — | — | — | Cập nhật và lưu cờ từ cấu hình tính năng của máy chủ. |
| <a id="desktop-93"></a>`367913` | Tạm dừng lượt vẽ khi ứng dụng bị ẩn | [events.go:2568](../events.go#L2568) `handleLoopEvent`, [runtime_perf.go:518](../runtime_perf.go#L518) `shouldRenderFrame` | — | [perf_p3_test.go:243](../perf_p3_test.go#L243) `TestPerfP3MinimizedSkipWindowEventsAndMotionCoalescing` | Đối chiếu nhánh kiểm tra trạng thái ẩn của cửa sổ chính. |
| <a id="controls-4"></a>`372379` | F5 · giới hạn số hội thoại của truy vấn tải trước | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [cursor_restart_guard_test.go:96](../cursor_restart_guard_test.go#L96) `TestRestartCursorWithoutVerifiedHistory` | max_preload_msg là 40. Việc tìm mốc hợp lệ gần nhất trong SQLite được giới hạn riêng để không quét toàn bộ kho. |
| <a id="runtime-32"></a>`372822` | Thiết lập cache tải tệp bản 26.12.20 | [profiles.go:838](../profiles.go#L838) `fetchImageSizedStatus`, [attachment.go:594](../attachment.go#L594) `openSafeMediaStreamInfo` | — | — | Giá trị mặc định không buộc bỏ cache. Chưa đối chiếu trường hợp tài khoản có cấu hình riêng. |
| <a id="media-82"></a>`372856` | Mặc định của tự tải ảnh sau đồng bộ | [image_prefetch.go:135](../image_prefetch.go#L135) `avatarCache.tickImagePrefetch` | — | — | JS mặc định tắt và ghi hạn 13 ngày. Tải trước trong vùng xem ở Go có mục tiêu khác. |
| <a id="sync-54"></a>`372856` | Giới hạn tải media sau đồng bộ | — | — | — | Mặc định tắt, validDays bằng 13. Chưa thấy cờ tương ứng trong hai repo. |
| <a id="media-155"></a>`372873` | Trạng thái mặc định của Guggy | — | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_test.go:28](../sticker_suggestion_test.go#L28) `TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches` | JS mặc định tắt enable_guggy. Core hiện cố định guggy bằng 0. |
| <a id="continuity-7"></a>`373080` | Đã xem · cấu hình gửi lại khi lỗi | [seen_retry.go:102](../seen_retry.go#L102) `network.canRetrySeen` | [receipt_retry.go:44](https://github.com/kami2k1/zalo-api/blob/main/receipt_retry.go#L44) `ReceiptConfig.ingestSeenRetry`, [receipt_retry.go:39](https://github.com/kami2k1/zalo-api/blob/main/receipt_retry.go#L39) `ReceiptConfig.CanRetrySeenCode`, [receipt.go:27](https://github.com/kami2k1/zalo-api/blob/main/receipt.go#L27) `Client.ingestReceiptConfig` | [receipt_retry_test.go:10](https://github.com/kami2k1/zalo-api/blob/main/receipt_retry_test.go#L10) `TestSeenRetryPolicyDefaultsOverridesAndIsolation` | Mặc định 72 giờ. Hai mã 114 và -69 không được thử lại. Cấu hình máy chủ tại dòng 365438 có thể thêm mã loại trừ hoặc tắt việc gửi lại. |
| <a id="sync-5"></a>`373132` | V1 · giới hạn chờ | [transfer_receive.go:137](../transfer_receive.go#L137) `PhoneTransferManager.waitPolicy`, [phone_sync_mode.go:28](../phone_sync_mode.go#L28) `configuredPhoneTransferMode` | [phone_sync_config.go:70](https://github.com/kami2k1/zalo-api/blob/main/phone_sync_config.go#L70) `defaultPhoneSyncConfig`, [phone_sync_config.go:163](https://github.com/kami2k1/zalo-api/blob/main/phone_sync_config.go#L163) `Client.ingestPhoneSyncConfig` | [phone_sync_mode_test.go:17](../phone_sync_mode_test.go#L17) `TestPhoneSyncModeUsesServerFlagsAndEntrySource` | Tách 180 giây xác nhận và 600 giây chờ gói, có thể đổi theo tài khoản. |
| <a id="cycle31b-8"></a>`373224` | Tách cờ nhóm chung trên hồ sơ và danh bạ | [profile_extra.go:162](../profile_extra.go#L162) `rowShowsPeerGroups`, [contact_center.go:3185](../contact_center.go#L3185) `contactCenterPanel.loadFriendCenterGroups` | [chat_display_config.go:74](https://github.com/kami2k1/zalo-api/blob/main/chat_display_config.go#L74) `Client.ingestChatDisplayConfig` | [chat_display_config_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/chat_display_config_test.go#L8) `TestCommonGroupsUseSeparateProfileAndContactFlags`, [profile_extra_test.go:175](../profile_extra_test.go#L175) `TestPeerGroupsDisabledAndHiddenAreNotShown` | Mặc định không tự bật hai cờ. Nhận giá trị máy chủ của từng tài khoản, không áp cờ của màn này sang màn kia. |
| <a id="cycle31b-28"></a>`373676` | Ảnh mới · thời hạn máy chủ xử lý ảnh | [photo_processing.go:16](../photo_processing.go#L16) `photoLoadPolicy`, [photo_processing.go:42](../photo_processing.go#L42) `photoProcessingDeadline` | [image_load_config.go:46](https://github.com/kami2k1/zalo-api/blob/main/image_load_config.go#L46) `Client.ingestImageLoadConfig`, [image_load_config.go:37](https://github.com/kami2k1/zalo-api/blob/main/image_load_config.go#L37) `Client.ImageLoadConfig` | [image_load_config_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/image_load_config_test.go#L8) `TestImageLoadConfigMergeZeroAndRestore`, [photo_processing_config_test.go:13](../photo_processing_config_test.go#L13) `TestPhotoProcessingSettingsFollowAccount` | Cấu hình gồm thời hạn xử lý, thời gian đợi lần đầu và giới hạn thử lại. Tôn trọng giá trị 0 do máy chủ chỉ định, dùng mặc định cho phiên cũ và không dùng lẫn cấu hình hai tài khoản. |
| <a id="receipts-4"></a>`375685` | Lịch sử · xử lý trạng thái nhập lại | [outbox.go:107](../outbox.go#L107) `network.correctArchivedReceipt`, [timeline.go:2204](../timeline.go#L2204) `resolveTimelineDelivery` | — | [read_status_sources_test.go:63](../read_status_sources_test.go#L63) `TestReadStatusImportedMessageAdvancesOnlyAfterReceipt` | Tách trạng thái đã tải tin cũ khỏi mốc báo đã xem của đối phương. Receipt thật vẫn được giữ khi nhập lại. |
| <a id="receipts-18"></a>`375721` | Hàng chờ · đối chiếu sau khi đã có mã chính thức | [outbox.go:747](../outbox.go#L747) `hasHistoryAck`, [outbox.go:876](../outbox.go#L876) `network.pendingPage`, [outbox.go:1176](../outbox.go#L1176) `network.restoreOutbox` | — | [receipt_restore_guard_test.go:178](../receipt_restore_guard_test.go#L178) `TestOutboxHistoryAmbiguousStoredAckNeedsRealConfirmation` | Không chuyển trạng thái đã xem giữa hai tin có mã máy chủ khác nhau khi cuộn qua nhiều trang hoặc mở lại. |
| <a id="desktop-94"></a>`385978` | Gửi trạng thái camera và micro cá nhân | [call_media_state.go:40](../call_media_state.go#L40) `callState.queueLocalMediaState`, [call_media_state.go:94](../call_media_state.go#L94) `callState.flushLocalMediaState` | [service_call.go:422](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L422) `CallService.GetInfo` | [call_r4_test.go:110](../call_r4_test.go#L110) `TestCallR4CameraToggleRuntimeMatrix`, [call_review_lifecycle_test.go:116](../call_review_lifecycle_test.go#L116) `TestReviewCameraOffKeepsRequestedStateAcrossCaptureFailure` | Mã 12006 có trường isOnCam và isOnMic riêng. Chưa xác minh bên kia nhận hình trên cuộc gọi thật. |
| <a id="controls-29"></a>`385983` | Cửa sổ cuộc gọi nhỏ · tách chia sẻ màn hình khỏi cờ camera | [call_ui.go:4501](../call_ui.go#L4501) `drawFloatingMinimizedCallBar` | — | [call_sharing_pip_test.go:25](../call_sharing_pip_test.go#L25) `TestCallSharingMiniPiPFramesSDL` | Bản PC truyền cờ chia sẻ riêng. Khi camera từ xa tắt, hình đang chia sẻ vẫn được ưu tiên nếu còn mới và cuộc gọi hoạt động. Thử với hai nguồn màu nhân tạo. |
| <a id="cycle31b-36"></a>`385983` | Cuộc gọi · khung chia sẻ và cửa sổ nhỏ | [av.go:1099](../av.go#L1099) `mediaBridge.playVideo`, [call_video_frames.go:79](../call_video_frames.go#L79) `videoSurface.readCallFrames`, [call_ui.go:2897](../call_ui.go#L2897) `callState.drawSplitScreen1v1`, [call_video_frames.go:139](../call_video_frames.go#L139) `mediaBridge.updateCallPreview` | — | [call_desktop_decode_test.go:33](../call_desktop_decode_test.go#L33) `TestDesktopReceivePixelsSDL`, [call_video_frames_test.go:44](../call_video_frames_test.go#L44) `TestDesktopPreviewPlanesAndReuse`, [call_sharing_pip_test.go:25](../call_sharing_pip_test.go#L25) `TestCallSharingMiniPiPFramesSDL`, [call_video_frames_test.go:75](../call_video_frames_test.go#L75) `TestDesktopPreviewVideoRange` | JS phân biệt chia sẻ màn hình với camera. Go giữ kích thước nguồn tới 1080p và đặt vừa khung. Kiểm bằng luồng H.264 cục bộ đổi kích thước, chưa kiểm đường truyền giữa hai thiết bị. |
| <a id="desktop-95"></a>`385983` | Điều phối lệnh chia sẻ màn hình cá nhân | [screen_share_transition.go:201](../screen_share_transition.go#L201) `callState.runScreenChange`, [calls.go:276](../calls.go#L276) `zaloCallTransport.RequestShareScreen` | [service_call.go:466](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L466) `CallService.RequestShareScreen` | [screen_share_transition_test.go:42](../screen_share_transition_test.go#L42) `TestScreenShareAsyncRechecksSourceBeforeFirstPacket` | Từ lệnh 12064 đến yêu cầu bật hoặc tắt chia sẻ. |
| <a id="desktop-96"></a>`386002` | Điều phối lệnh chia sẻ màn hình nhóm | [screen_share_transition.go:196](../screen_share_transition.go#L196) `callState.runScreenChange`, [calls.go:315](../calls.go#L315) `zaloCallTransport.GroupCallShareScreen` | [service_call.go:430](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L430) `CallService.GroupCallShareScreen` | [screen_share_transition_test.go:42](../screen_share_transition_test.go#L42) `TestScreenShareAsyncRechecksSourceBeforeFirstPacket` | Lệnh 12044 kèm trạng thái mic và hình. |
| <a id="desktop-97"></a>`386097` | Nhận biết cuộc gọi đến cá nhân và nhóm | [calls.go:654](../calls.go#L654) `parseIncomingOfferSignal` | — | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming`, [calls_p6c_test.go:291](../calls_p6c_test.go#L291) `TestCallsP6CIncomingGroupRealRTPMediaTransport` | Cùng phân biệt request và group_request. |
| <a id="desktop-98"></a>`386108` | Bỏ tín hiệu điều khiển cuộc gọi quá 60 giây | [calls.go:667](../calls.go#L667) `parseIncomingOfferSignal`, [calls.go:2239](../calls.go#L2239) `callState.handleSignal` | — | [calls_test.go:1294](../calls_test.go#L1294) `TestCallUpstreamParityStaleRetryAndWireRules` | JS kiểm tra thời gian tại handleControl. Go có kiểm tra ở lời mời, chưa thấy bước này ở đầu handleSignal cho cuộc gọi đang diễn ra. |
| <a id="cycle31b-42"></a>`393921` | Thẻ Zinstant · nội dung đọc được sau Sync2 | [sync_v2_proto.go:1311](../sync_v2_proto.go#L1311) `Sync2MessageChunkToTransferEntries`, [internal/inbox/card.go:2351](../internal/inbox/card.go#L2351) `zinstantPreview`, [internal/inbox/card.go:2335](../internal/inbox/card.go#L2335) `TemplateCard.applyZinstantV2` | — | [zinstant_pc_actions_test.go:11](../zinstant_pc_actions_test.go#L11) `TestSync2ZinstantPreservesReadableFields`, [internal/inbox/zinstant_metadata_test.go:11](../internal/inbox/zinstant_metadata_test.go#L11) `TestZinstantV2ReadableMetadata` | Bảo toàn trường dữ liệu và tin tóm tắt trên PC. Khi có nội dung tiếng Việt phù hợp, thẻ hiển thị nội dung đó và không in metadata kỹ thuật. |
| <a id="media-72"></a>`408458` | Dùng JPEG khi không hỗ trợ JPEG XL | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL`, [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | Go thay định dạng đường dẫn sang JPEG trên nguồn hợp lệ và giữ tham số còn lại. |
| <a id="desktop-99"></a>`414400` | Tạo tác vụ tìm tin nhắn toàn cục | [all_search.go:1758](../all_search.go#L1758) `globalSearchState.recompute`, [all_search.go:722](../all_search.go#L722) `archive.scanSearch` | — | [leave_review_test.go:221](../leave_review_test.go#L221) `TestGlobalSearchCancelsSupersededArchiveScans`, [history_search_test.go:357](../history_search_test.go#L357) `TestHistorySearchTimeoutAndCancellation` | JS dùng mã tác vụ IPC có thể hủy. Go hủy truy vấn cũ qua context. |
| <a id="desktop-100"></a>`414471` | Giới hạn số kết quả mỗi cuộc trò chuyện | [all_search.go:708](../all_search.go#L708) `archive.globalSearch`, [all_search.go:778](../all_search.go#L778) `archive.scanSearch` | — | [history_search_test.go:408](../history_search_test.go#L408) `TestAllSearchVietnamesePaginationHiddenAndJump` | JS V3 mặc định một kết quả mỗi hội thoại. Vòng quét Go giới hạn 50 kết quả chung và có thể lấy nhiều tin cùng hội thoại. |
| <a id="controls-7"></a>`418035` | Kho tin · bỏ mã giả trong danh sách tin có trên máy | [cloud.go:443](../cloud.go#L443) `collectLocalGlobalMsgIDs`, [internal/inbox/provisional.go:12](../internal/inbox/provisional.go#L12) `IsProvisionalID` | — | [receipt_provisional_test.go:11](../receipt_provisional_test.go#L11) `TestProvisionalIDCannotBecomeServerReadOrSyncCursor` | Bản PC lọc isFakeId trước khi tạo localMsgIds. Dạng ID cũ của bản Go cần xét thêm mã thiết bị. |
| <a id="sync-116"></a>`418038` | My Documents · chọn API lịch sử | [cloud.go:231](../cloud.go#L231) `isCloudHistorySupported`, [cloud.go:471](../cloud.go#L471) `fetchCloudHistoryPage`, [cloud.go:522](../cloud.go#L522) `fetchCloudRangeV2` | [service_cloud.go:373](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L373) `CloudService.GetRecentV2`, [service_cloud.go:388](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L388) `CloudService.GetOldV2`, [service_cloud.go:402](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L402) `CloudService.RangeGetV2` | [document_history_test.go:104](../document_history_test.go#L104) `TestMyDocumentsJumpUsesSupportedDirectHistory`, [my_documents_history_regression_test.go:14](../my_documents_history_regression_test.go#L14) `TestMyDocumentsSyncPersistsDirectCheckpoint` | SendToMe dùng isOA bằng 1 khi truy vấn, mặc dù ô hội thoại không phải OA. |
| <a id="sync-117"></a>`418041` | My Documents · tải từ mới về cũ | [document_history.go:167](../document_history.go#L167) `archive.syncDocumentHistory`, [cloud.go:505](../cloud.go#L505) `convertCloudHistoryPage` | [service_cloud.go:418](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L418) `CloudService.FetchRecentV2`, [service_cloud.go:428](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L428) `CloudService.FetchOldV2` | [document_replay_test.go:14](../document_replay_test.go#L14) `TestMyDocumentsHistoryStaysOnOldEndpoint`, [document_replay_test.go:188](../document_replay_test.go#L188) `TestMyDocumentsOlderPageStopsWithoutOldCursor` | getCM nhận cờ trang cũ. Go duy trì mốc trang riêng cho lịch sử tài liệu. |
| <a id="sync-118"></a>`418044` | My Documents · nhảy đến tin | [cloud.go:522](../cloud.go#L522) `fetchCloudRangeV2`, [shared_board.go:2495](../shared_board.go#L2495) `jumpBoardMessage` | [service_cloud.go:438](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L438) `CloudService.FetchRangeV2` | [document_history_test.go:104](../document_history_test.go#L104) `TestMyDocumentsJumpUsesSupportedDirectHistory`, [document_history_test.go:123](../document_history_test.go#L123) `TestMyDocumentsJumpUsesUniqueAliasAndRespectsDeletions` | Nhánh nhảy chuyển msgJump thành giá trị đúng. |
| <a id="sync-119"></a>`418047` | My Documents · tải phía dưới | [cloud.go:522](../cloud.go#L522) `fetchCloudRangeV2` | [service_cloud.go:402](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L402) `CloudService.RangeGetV2` | [document_replay_test.go:104](../document_replay_test.go#L104) `TestMyDocumentsOlderPageHonorsInFlightRemovals` | Cùng route rgetv2 với thao tác nhảy nhưng msgJump bằng 0. |
| <a id="controls-9"></a>`418280` | Lịch sử · tách dữ liệu điều khiển khỏi danh sách tin | [cloud.go:280](../cloud.go#L280) `convertCloudPage`, [profiles.go:400](../profiles.go#L400) `applyPreviewsSnapshot`, [internal/inbox/inbox.go:680](../internal/inbox/inbox.go#L680) `Store.Bind` | [model/history_control.go:12](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L12) `MsgType.IsHistoryControl` | [message_control_test.go:35](../message_control_test.go#L35) `TestHistoryControlPreviewsAndReplayDoNotAdvanceOnEnvelope` | Không tạo hội thoại, tăng chưa đọc hay xác nhận gửi cho vỏ lệnh. Cờ byPassFilter của PC chỉ liên quan luồng chuyên biệt. |
| <a id="receipts-9"></a>`419348` | Nhóm · tách danh sách đã nhận khỏi người đã xem | [outbound_activity.go:821](../outbound_activity.go#L821) `extractStatusWatermarks`, [message_info_status.go:40](../message_info_status.go#L40) `messageReceiptDetail` | [client_events.go:554](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L554) `DecodeMessageReceipt` | [receipt_peer_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/receipt_peer_test.go#L8) `TestGroupReadDoesNotNameDeliveryOnlyPeers`, [receipt_boundary_test.go:80](../receipt_boundary_test.go#L80) `TestHydrationPreservesEachReadersOwnCursor` | Hai danh sách seen và deliver có ý nghĩa khác nhau. Mốc đã xem không nêu người đọc không được gán cho mọi người đã nhận. |
| <a id="receipts-11"></a>`419552` | Chi tiết tin · loại mã tạm và tin gửi cho mình | [message_info_status.go:40](../message_info_status.go#L40) `messageReceiptDetail`, [timeline.go:2204](../timeline.go#L2204) `resolveTimelineDelivery` | — | [receipt_provisional_test.go:11](../receipt_provisional_test.go#L11) `TestProvisionalIDCannotBecomeServerReadOrSyncCursor` | Đường xử lý thông tin đã xem của PC loại SendToMe và mã tạm. Test này tập trung vào mã tạm. |
| <a id="receipts-12"></a>`419641` | Đã xem · không gán mốc máy chủ cho bản tạm | [outbound_activity.go:50](../outbound_activity.go#L50) `peerReadCursor.covers`, [internal/inbox/inbox.go:2416](../internal/inbox/inbox.go#L2416) `Store.decorate` | — | [receipt_provisional_test.go:11](../receipt_provisional_test.go#L11) `TestProvisionalIDCannotBecomeServerReadOrSyncCursor` | Giữ biên xác nhận riêng cho tin còn thiếu mã máy chủ, kể cả lúc chỉ có mốc thời gian. |
| <a id="receipts-15"></a>`419684` | Đã xem · so thời gian tại ranh giới hai tin | [outbound_activity.go:921](../outbound_activity.go#L921) `network.threadReceiptStatus`, [internal/inbox/inbox.go:2416](../internal/inbox/inbox.go#L2416) `Store.decorate` | — | [receipt_restore_guard_test.go:10](../receipt_restore_guard_test.go#L10) `TestReceiptWithoutIDRequiresEarlierSendTime`, [receipt_boundary_test.go:61](../receipt_boundary_test.go#L61) `TestExplicitReceiptIDDisablesTimestampFallback` | Khi thiếu mã tin, thời gian gửi phải sớm hơn thời gian xác nhận. Khi có mã, ưu tiên đúng giới hạn mã. |
| <a id="receipts-16"></a>`419783` | Đã xem · đối chiếu bản ghi giao nhận sau khởi động lại | [outbox.go:85](../outbox.go#L85) `deliveryRecord.removeOwnReceipt`, [outbox.go:107](../outbox.go#L107) `network.correctArchivedReceipt`, [outbox.go:1176](../outbox.go#L1176) `network.restoreOutbox` | — | [receipt_restore_guard_test.go:28](../receipt_restore_guard_test.go#L28) `TestReceiptRestoreRejectsOwnReaderAndKeepsRemoteSeen` | Không dùng chính tài khoản đang đăng nhập làm bằng chứng đối phương đã xem. Giữ bằng chứng hợp lệ của bên kia. |
| <a id="sync-142"></a>`420651` | Ghim hội thoại · tiêu chí xếp hạng | [internal/inbox/pins.go:11](../internal/inbox/pins.go#L11) `Store.Pin`, [internal/inbox/inbox.go:2341](../internal/inbox/inbox.go#L2341) `Store.Snapshot` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | Bản PC lấy getPinTime riêng cho từng hội thoại. |
| <a id="sync-143"></a>`420673` | Ghim hội thoại · sắp thứ tự hiển thị | [internal/inbox/inbox.go:2341](../internal/inbox/inbox.go#L2341) `Store.Snapshot` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | Danh sách ghim có ưu tiên giảm dần, phần còn lại xếp theo thời điểm tin cuối. |
| <a id="desktop-101"></a>`445305` | Tìm nhanh tệp trong kết quả chung | [all_search.go:722](../all_search.go#L722) `archive.scanSearch`, [all_search.go:1346](../all_search.go#L1346) `matchingSearchFile`, [all_search.go:2929](../all_search.go#L2929) `drawGlobalSearchResultsPane` | — | [search_history_regression_test.go:64](../search_history_regression_test.go#L64) `TestSearchTabsAvoidUnrelatedArchiveScans` | JS truy vấn tối đa 8 tệp ở nhánh này. Go gom đến 50 kết quả và chỉ vẽ 3 ở phần tổng hợp. |
| <a id="media-89"></a>`445511` | Phát lại sticker khi thay đổi lựa chọn | [sticker_suggestion.go:338](../sticker_suggestion.go#L338) `stickerSuggestionState.replay`, [sticker_suggestion.go:655](../sticker_suggestion.go#L655) `stickerSuggestionKey` | — | [sticker_suggestion_motion_test.go:47](../sticker_suggestion_motion_test.go#L47) `TestStickerSuggestionSpriteAutoplayAndReplaySDL` | JS gọi lại thao tác phát khi mục sticker được chọn. |
| <a id="continuity-15"></a>`445525` | Gợi ý sticker · hiển thị và phục hồi ảnh xem trước | [sticker_suggestion.go:352](../sticker_suggestion.go#L352) `stickerSuggestionState.motionDeadline`, [sticker_suggestion.go:369](../sticker_suggestion.go#L369) `stickerSuggestionState.retryDeadline`, [sticker_suggestion.go:490](../sticker_suggestion.go#L490) `stickerSuggestionWheel` | — | [sticker_suggestion_recovery_test.go:50](../sticker_suggestion_recovery_test.go#L50) `TestStickerSuggestionStaticPosterRecoversWhileIdleSDL` | Nhánh sticker dùng thành phần riêng. Hẹn giờ 5 giây trong nhánh ảnh thường không áp dụng trực tiếp cho sticker. Go kiểm tra lại khi mục còn nhìn thấy và cửa sổ có tiêu điểm. |
| <a id="media-90"></a>`445528` | Thử lại khi tải ảnh của gợi ý lỗi | [sticker_suggestion.go:369](../sticker_suggestion.go#L369) `stickerSuggestionState.retryDeadline`, [sticker_suggestion.go:416](../sticker_suggestion.go#L416) `stickerSuggestionState.tickMotion` | — | [sticker_suggestion_poster_test.go:91](../sticker_suggestion_poster_test.go#L91) `TestStickerSuggestionRetryWakesIdleStripSDL` | JS giới hạn một lần thử lại ở thành phần này. Cần kiểm số lần theo loại ảnh trong Go. |
| <a id="media-91"></a>`445564` | Tự phát sticker đề xuất năm vòng | [sticker_suggestion.go:515](../sticker_suggestion.go#L515) `drawStickerSuggestionStrip`, [sticker_suggestion.go:416](../sticker_suggestion.go#L416) `stickerSuggestionState.tickMotion` | — | [sticker_suggestion_motion_test.go:47](../sticker_suggestion_motion_test.go#L47) `TestStickerSuggestionSpriteAutoplayAndReplaySDL`, [sticker_suggestion_motion_test.go:106](../sticker_suggestion_motion_test.go#L106) `TestStickerSuggestionAnimatedWebPLazyAndStaticSDL` | JS đặt năm vòng và tự dừng. Go có nhánh hoạt ảnh sprite và WebP. |
| <a id="media-149"></a>`445591` | Hiển thị ảnh động trong ô gợi ý | [sticker_suggestion.go:579](../sticker_suggestion.go#L579) `drawSuggestedGIF`, [sticker_suggestion.go:600](../sticker_suggestion.go#L600) `keepPopoutSuggestionGIFsVisible`, [animated_gif.go:1330](../animated_gif.go#L1330) `tickTimelineGIFs` | — | [sticker_suggestion_gif_test.go:201](../sticker_suggestion_gif_test.go#L201) `TestStickerSuggestionGIFMotionSDL`, [sticker_suggestion_gif_test.go:255](../sticker_suggestion_gif_test.go#L255) `TestPopoutSuggestionGIFSelectionSDL` | Dùng ảnh xem trước và kích thước ô 65 × 65. Cửa sổ phụ vẽ lại từ khung ảnh đã giải mã. |
| <a id="media-92"></a>`445623` | Nhấn sticker trong thanh gợi ý | [sticker_suggestion.go:613](../sticker_suggestion.go#L613) `sendSuggestedItem`, [sticker_suggestion.go:637](../sticker_suggestion.go#L637) `stickerSuggestionClick` | [service_message.go:617](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L617) `MessageService.SendSticker`, [service_group.go:468](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L468) `GroupService.SendSticker` | [sticker_suggestion_test.go:157](../sticker_suggestion_test.go#L157) `TestStickerSuggestionExplicitSelectionAndMouseBounds` | Chọn theo chỉ số trong dải gợi ý. |
| <a id="media-93"></a>`445643` | GIF nằm ngay sau sticker đề xuất | [sticker_suggestion.go:76](../sticker_suggestion.go#L76) `parseSuggestionGIFs`, [sticker_suggestion.go:515](../sticker_suggestion.go#L515) `drawStickerSuggestionStrip`, [sticker_suggestion.go:579](../sticker_suggestion.go#L579) `drawSuggestedGIF` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire`, [sticker_suggestion_gif_test.go:201](../sticker_suggestion_gif_test.go#L201) `TestStickerSuggestionGIFMotionSDL` | Go ghép GIF sau các sticker đã lọc. Chỉ hiển thị mục đủ nguồn gửi và kích thước gốc. |
| <a id="media-94"></a>`445663` | Guggy trong dải gợi ý | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | JS có nhánh Guggy khi bật cấu hình. Mặc định PC tắt. Go gửi cờ 0 và bỏ qua mục Guggy. |
| <a id="media-95"></a>`445819` | Xác nhận mục được chọn bằng Enter | [sticker_suggestion.go:655](../sticker_suggestion.go#L655) `stickerSuggestionKey`, [sticker_suggestion.go:613](../sticker_suggestion.go#L613) `sendSuggestedItem` | — | [sticker_suggestion_test.go:157](../sticker_suggestion_test.go#L157) `TestStickerSuggestionExplicitSelectionAndMouseBounds`, [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire`, [sticker_suggestion_gif_test.go:126](../sticker_suggestion_gif_test.go#L126) `TestStickerSuggestionGIFOnlyAndThreadGuard` | Go phân loại sticker và GIF sau khi kiểm lại hội thoại. Nhánh Guggy đang tắt theo mặc định. |
| <a id="media-150"></a>`445831` | Chọn GIF bằng bàn phím | [sticker_suggestion.go:655](../sticker_suggestion.go#L655) `stickerSuggestionKey`, [sticker_suggestion.go:613](../sticker_suggestion.go#L613) `sendSuggestedItem`, [gif_picker.go:2156](../gif_picker.go#L2156) `submitGIFWithSource` | — | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire`, [sticker_suggestion_gif_test.go:255](../sticker_suggestion_gif_test.go#L255) `TestPopoutSuggestionGIFSelectionSDL` | Trừ số sticker đã lọc để xác định đúng chỉ số GIF và kiểm lại cuộc trò chuyện nguồn. |
| <a id="media-151"></a>`445861` | Gửi GIF từ dải gợi ý | [sticker_suggestion.go:613](../sticker_suggestion.go#L613) `sendSuggestedItem`, [gif_picker.go:2156](../gif_picker.go#L2156) `submitGIFWithSource` | [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF`, [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF` | [sticker_suggestion_gif_test.go:187](../sticker_suggestion_gif_test.go#L187) `TestStickerSuggestionGIFDoesNotClearOnRejectedSend` | Chỉ xóa bản nháp nếu hàng đợi đã nhận yêu cầu. |
| <a id="media-96"></a>`445868` | Cuộn dải tới mục được chọn | [sticker_suggestion.go:474](../sticker_suggestion.go#L474) `scrollToSuggestion` | — | [sticker_suggestion_test.go:233](../sticker_suggestion_test.go#L233) `TestStickerSuggestionNarrowScrollAndSettings` | Điều chỉnh vùng cuộn theo vị trí mục và kích thước dải. |
| <a id="media-97"></a>`445952` | Cuộn ngang dải gợi ý bằng chuột | [sticker_suggestion.go:490](../sticker_suggestion.go#L490) `stickerSuggestionWheel` | — | [sticker_suggestion_test.go:233](../sticker_suggestion_test.go#L233) `TestStickerSuggestionNarrowScrollAndSettings` | Dải đề xuất nhận sự kiện cuộn riêng. |
| <a id="media-98"></a>`445969` | Mở cài đặt từ dải gợi ý | [sticker_suggestion.go:471](../sticker_suggestion.go#L471) `suggestionSetting`, [sticker_suggestion.go:637](../sticker_suggestion.go#L637) `stickerSuggestionClick` | — | [sticker_suggestion_test.go:233](../sticker_suggestion_test.go#L233) `TestStickerSuggestionNarrowScrollAndSettings` | Nút cài đặt nằm cạnh các mục gợi ý. |
| <a id="sync-98"></a>`459488` | Ghim hội thoại · gửi thay đổi | [actions.go:3249](../actions.go#L3249) `pinConversation`, [sync.go:2876](../sync.go#L2876) `perform` | [service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [conversation_pins_test.go:83](../conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` | Thao tác ghim và bỏ ghim đi qua updatePinnedConversationsV2. |
| <a id="sync-99"></a>`459490` | Ghim hội thoại · thứ tự | [internal/inbox/pins.go:11](../internal/inbox/pins.go#L11) `Store.Pin`, [internal/inbox/inbox.go:2341](../internal/inbox/inbox.go#L2341) `Store.Snapshot` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | Duy trì thứ tự ghim độc lập với thời gian tin nhắn mới. |
| <a id="sync-100"></a>`459506` | Ghim hội thoại · thay thế danh sách | [conversation_pins.go:91](../conversation_pins.go#L91) `network.loadPinned`, [internal/inbox/pins.go:64](../internal/inbox/pins.go#L64) `Store.ReplacePins` | [service_conv.go:162](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L162) `ConvService.ListPinned` | [conversation_pins_test.go:16](../conversation_pins_test.go#L16) `TestConversationPinsServerListReplacesBothTabs` | Thay danh sách ghim theo máy chủ, gỡ mục cũ và giữ thao tác đã xác nhận trong lúc tải. |
| <a id="cycle31b-5"></a>`475636` | Đầu chat · chỉ mở nhóm chung khi số nhóm dương | [chat_header.go:396](../chat_header.go#L396) `drawChatHeaderV2`, [chat_header.go:771](../chat_header.go#L771) `chatHeaderClick`, [profiles.go:1911](../profiles.go#L1911) `strangerMutualGroupsCount` | — | [header_pins_p4_test.go:341](../header_pins_p4_test.go#L341) `TestHeaderP4ClickRoutingAndSearchInfoMutualExclusion` | Bấm số nhóm chung mở bảng thông tin của đúng người. Trạng thái rỗng không tạo vùng bấm. |
| <a id="desktop-102"></a>`477718` | Truy vấn tệp theo trang | [all_search.go:1341](../all_search.go#L1341) `archive.searchFiles`, [all_search.go:722](../all_search.go#L722) `archive.scanSearch` | — | [search_history_regression_test.go:64](../search_history_regression_test.go#L64) `TestSearchTabsAvoidUnrelatedArchiveScans`, [history_search_test.go:408](../history_search_test.go#L408) `TestAllSearchVietnamesePaginationHiddenAndJump` | JS nhận offset và số lượng. Hàm Go nhận lọc đuôi tệp và thời điểm, không nhận offset riêng. |
| <a id="cycle31b-41"></a>`477807` | Tìm kiếm · bỏ kết quả của truy vấn cũ | [all_search.go:2156](../all_search.go#L2156) `globalSearchState.openFile`, [history_search.go:325](../history_search.go#L325) `network.pollSearch` | — | [search_jump_identity_test.go:238](../search_jump_identity_test.go#L238) `TestSearchJumpStaleResultList` | Giữ đúng từ khóa, bộ lọc và cửa sổ. Mốc này kiểm việc điều hướng tới kết quả, chưa bao gồm toàn bộ bố cục thanh tìm kiếm. |
| <a id="cycle31b-40"></a>`478033` | Kết quả tìm kiếm · mở đúng tin còn hiển thị | [all_search.go:1155](../all_search.go#L1155) `jumpSearchResult`, [all_search.go:2130](../all_search.go#L2130) `globalSearchState.openMessage`, [history_search.go:157](../history_search.go#L157) `historyMatch.prepareForDisplay` | — | [search_jump_identity_test.go:178](../search_jump_identity_test.go#L178) `TestSearchJumpGlobalExactAndMissingResult`, [search_jump_identity_test.go:285](../search_jump_identity_test.go#L285) `TestSearchJumpLoadedHistoryDropsClearedNeighbours` | Không dùng lại trích đoạn cũ nếu tin đã bị xóa hoặc thu hồi. Tách tìm theo ID chính xác khỏi cơ chế dùng mã phụ của ghim. |
| <a id="cycle31b-4"></a>`481198` | Đầu chat · nạp thông tin người lạ theo common_gr.profile | [profiles.go:1954](../profiles.go#L1954) `requestStrangerMutualGroups`, [chat_header.go:396](../chat_header.go#L396) `drawChatHeaderV2`, [profile_extra.go:157](../profile_extra.go#L157) `peerGroupsEnabled` | [service_profile.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L296) `ProfileService.GetExtraFor`, [chat_display_config.go:65](https://github.com/kami2k1/zalo-api/blob/main/chat_display_config.go#L65) `Client.ChatDisplayConfig` | [related_groups_parity_test.go:40](../related_groups_parity_test.go#L40) `TestRelatedGroupHeaderReadsProfileExtra`, [related_groups_parity_test.go:102](../related_groups_parity_test.go#L102) `TestRelatedGroupDelayedHeaderAfterLogout` | Chỉ lấy nhóm khi bật cờ hồ sơ. Phản hồi của phiên cũ không sửa số nhóm ở phiên mới. Lọc nhóm đã ẩn hoặc đã rời trên giao diện. |
| <a id="viewer-30"></a>`501051` | Tính vùng ảnh khi thay kích thước cửa sổ | [photo_viewer_layout.go:17](../photo_viewer_layout.go#L17) `viewerFitBounds` | — | [photo_viewer_parity_test.go:93](../photo_viewer_parity_test.go#L93) `TestViewerNoImplicitUpscaleSDL` | Đường mặc định tính theo chiều trong của cửa sổ, trừ phần dành cho dải bên, thanh tiêu đề, thanh dưới và khoảng dọc 40 px. |
| <a id="cycle31b-6"></a>`503646` | Bảng phải · nhóm chung và thêm vào nhóm | [right_panel.go:5328](../right_panel.go#L5328) `rightPanelState.mutualAction`, [right_panel.go:1383](../right_panel.go#L1383) `rightPanelState.loadGeneralAsync`, [right_panel.go:1879](../right_panel.go#L1879) `rightPanelState.loadMutualAsync` | [service_profile.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L296) `ProfileService.GetExtraFor` | [profile_extra_test.go:175](../profile_extra_test.go#L175) `TestPeerGroupsDisabledAndHiddenAreNotShown` | Đã kiểm các trường hợp chưa xác định, chỉ còn nhóm ẩn, người lạ không có nhóm và bạn bè chưa có nhóm. Cờ danh bạ và cờ hồ sơ hoạt động độc lập. |
| <a id="cycle31b-33"></a>`508990` | Trình ảnh · nhận diện ảnh được chọn khi URL thay đổi | [photo_viewer.go:115](../photo_viewer.go#L115) `photoEntry.sameSelection`, [photo_viewer.go:1591](../photo_viewer.go#L1591) `collectPhotoEntries`, [panel_photo_source.go:51](../panel_photo_source.go#L51) `panelPhotoSource.neighbors` | — | [photo_viewer_identity_test.go:35](../photo_viewer_identity_test.go#L35) `TestViewerIdentityAlbumRefreshDoesNotDuplicateRail`, [photo_viewer_identity_test.go:172](../photo_viewer_identity_test.go#L172) `TestViewerIdentityPanelRefreshSelectsSameAlbumItem` | Ràng buộc lịch sử theo hội thoại, tin và mục trong album để làm mới đường dẫn mà không nhân đôi ảnh. |
| <a id="desktop-103"></a>`509195` | Đọc danh sách tìm kiếm gần đây | [all_search.go:350](../all_search.go#L350) `recentSearchStore.recentEntries`, [all_search.go:428](../all_search.go#L428) `recentContactLimit`, [all_search.go:435](../all_search.go#L435) `recentSearchStore.visibleEntries` | — | [all_search_pc_test.go:78](../all_search_pc_test.go#L78) `TestSearchPCRecentSearchSyncFlagsAndBatch` | Hàm JS mặc định lấy 5 mục. Go lấy giới hạn từ cấu hình hiển thị khi trực tuyến. |
| <a id="desktop-104"></a>`509210` | Đưa liên hệ vừa tìm lên đầu | [all_search.go:440](../all_search.go#L440) `recentSearchStore.recordLocalRecent`, [all_search.go:456](../all_search.go#L456) `recentSearchStore.editRecent` | — | [all_search_pc_test.go:65](../all_search_pc_test.go#L65) `TestSearchPCRecentContactWire`, [all_search_pc_test.go:78](../all_search_pc_test.go#L78) `TestSearchPCRecentSearchSyncFlagsAndBatch` | Loại bản trùng theo ID trước khi thêm lên đầu. |
| <a id="desktop-105"></a>`509222` | Bỏ liên hệ khỏi lịch sử tìm | [all_search.go:450](../all_search.go#L450) `recentSearchStore.removeLocalRecent`, [all_search.go:456](../all_search.go#L456) `recentSearchStore.editRecent` | — | [all_search_pc_test.go:78](../all_search_pc_test.go#L78) `TestSearchPCRecentSearchSyncFlagsAndBatch` | Xóa mục được chọn khỏi danh sách theo ID. |
| <a id="cycle31b-24"></a>`534576` | Cuộn lịch sử · bảo toàn ranh giới khi có tin mới | [paging.go:16](../paging.go#L16) `readTimelineWindow`, [paging.go:24](../paging.go#L24) `joinTimelineWindow`, [internal/inbox/inbox.go:2377](../internal/inbox/inbox.go#L2377) `Store.PageWithRetention` | — | [paging_live_gap_test.go:223](../paging_live_gap_test.go#L223) `TestPagingLiveGapBothWindows`, [paging_live_gap_test.go:105](../paging_live_gap_test.go#L105) `TestPagingLiveGapPopoutReplyWhileReading` | Kiểm tin mới khi đang đọc phía trên, kể cả khi trả lời từ cửa sổ phụ. Đọc tối đa bốn trang liền nhau trong bộ nhớ. |
| <a id="viewer-31"></a>`538134` | Cờ chọn thành phần xem ảnh V2 | [photo_viewer.go:594](../photo_viewer.go#L594) `openPhotoEntryFrom` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Cấu hình mặc định bật media_viewer và tắt enable_nw_photo_player. Không suy cấu hình riêng của tài khoản từ giá trị này. Go dùng trình xem SDL chung, chưa có hai nhánh trình ảnh theo cờ này. |
| <a id="viewer-32"></a>`538137` | Kích thước cửa sổ ảnh V2 | [multiwin.go:1645](../multiwin.go#L1645) `computePTVInitialBounds`, [multiwin.go:1686](../multiwin.go#L1686) `ensurePhotoSubWindow` | — | [window_caption_test.go:319](../window_caption_test.go#L319) `TestPhotoViewerV2BoundsUseOpenerDPIAndKeepCaptionOnScreen` | Kích thước mở mặc định có giới hạn dưới 760 × 480 và trên 1920 × 1080. Phân biệt với giới hạn của ảnh nằm bên trong. |
| <a id="viewer-33"></a>`538141` | Mốc hiện vòng tải ảnh V2 | [photo_viewer_layout.go:10](../photo_viewer_layout.go#L10) `viewerLoadingDelay` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Giá trị dự phòng là 400 mili giây trước khi báo đang tải ảnh lớn. Không phải bộ đếm thời gian yêu cầu mạng. |
| <a id="desktop-106"></a>`554371` | Mở bảng tìm gần đây từ trung tâm thông báo | [all_search.go:2419](../all_search.go#L2419) `drawRecentSearchPane` | — | [all_search_pc_test.go:18](../all_search_pc_test.go#L18) `TestSearchPCHiddenAndStaleActivation` | Đã xác định màn hình đích trong Go, chưa xác nhận cùng lối mở từ thông báo. |
| <a id="media-74"></a>`580993` | Thứ tự thử các mức ảnh | [photo_preview_cache.go:194](../photo_preview_cache.go#L194) `photoPreviewSources`, [photo_preview_cache.go:260](../photo_preview_cache.go#L260) `resolvePhotoPreview` | — | [photo_album_sdl_test.go:319](../photo_album_sdl_test.go#L319) `TestPhotoFallbackFlagAndNestedSources`, [photo_album_sdl_test.go:95](../photo_album_sdl_test.go#L95) `TestPhotoAlbumFrameStaysCompleteSDL` | Nhánh JS này thử thường, HD, gốc sau khi loại trùng. Go ưu tiên thường ở album và HD cho ảnh đơn. |
| <a id="media-75"></a>`581091` | Lỗi nguồn ảnh hoặc lỗi mạng | [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry`, [photo_viewer_failure_test.go:88](../photo_viewer_failure_test.go#L88) `TestPhotoViewerFailureUpgradeKeepsCurrentImage` | Go giữ ảnh đang có khi nâng chất lượng thất bại. |
| <a id="media-76"></a>`581107` | Thử tải ảnh lại khi có mạng | [photo_preview_cache.go:260](../photo_preview_cache.go#L260) `resolvePhotoPreview`, [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus` | — | [photo_preview_quality_test.go:190](../photo_preview_quality_test.go#L190) `TestPhotoTransientRetryWithoutScrolling` | Go có thử lại lỗi tạm thời. Chưa xác nhận bám sự kiện khôi phục mạng như JS. |
| <a id="refresh-12"></a>`581108` | Ảnh trong chat · giữ hình xem trước trong lúc tải | [photo_placeholder.go:32](../photo_placeholder.go#L32) `pendingPhotoPlaceholder`, [photo_preview_cache.go:194](../photo_preview_cache.go#L194) `photoPreviewSources`, [message_cards.go:2569](../message_cards.go#L2569) `cardView.drawPhoto`, [message_cards.go:2725](../message_cards.go#L2725) `cardView.drawAlbum` | — | [photo_placeholder_test.go:59](../photo_placeholder_test.go#L59) `TestPhotoInlinePlaceholderOriginalFallbackSDL` | PC dùng previewThumb trong khi chờ. Go tiếp tục hiển thị hình tạm khi nguồn cuối chưa tải xong và chỉ báo lỗi sau khi đã thử hết. |
| <a id="media-77"></a>`581124` | Cho phép bấm tải ảnh lại | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Đã có kiểm thử thao tác thử lại trong trình xem. |
| <a id="media-80"></a>`590962` | Tải lại ảnh và bỏ bộ nhớ đệm | [profiles.go:821](../profiles.go#L821) `fetchImageSizedStatus`, [attachment.go:587](../attachment.go#L587) `openSafeMediaStreamInfo` | — | [photo_viewer_failure_test.go:44](../photo_viewer_failure_test.go#L44) `TestPhotoViewerFailureHTTPAndRetry` | JS truyền disableCache. Hai đường GET đã đọc chưa đặt tùy chọn tương tự. |
| <a id="cycle31b-48"></a>`619212` | Lời mời · sắp theo thời điểm nhận | [contact_center.go:539](../contact_center.go#L539) `sortFriendCenterRuns`, [contact_center.go:551](../contact_center.go#L551) `decodeRecommendations` | [service_friend.go:311](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L311) `FriendService.ListRecommendsV2` | [contact_center_related_test.go:333](../contact_center_related_test.go#L333) `TestFriendCenterStableUnknownSourcesAndInvitationTimes` | Ưu tiên recommTime, dùng friendRequestFetchTime khi thiếu. Giữ thứ tự các mục đồng hạng. |
| <a id="media-83"></a>`619834` | Kiểm tra cache và tình trạng tin nhắn | [photo_saved_index.go:159](../photo_saved_index.go#L159) `savedPhotoCache.availability`, [photo_saved.go:116](../photo_saved.go#L116) `savedPhotoCache.load` | — | [photo_saved_index_test.go:197](../photo_saved_index_test.go#L197) `TestSavedPhotoIndexVisibility`, [photo_saved_index_test.go:240](../photo_saved_index_test.go#L240) `TestSavedPhotoIndexUnknownVisibilityAndForget` | Go xác thực khả năng hiển thị tin trước khi dùng lại ảnh đã lưu. |
| <a id="media-84"></a>`619984` | Thử hết các nguồn ảnh trong tin trước khi tìm bản trên cloud | [photo_preview_cache.go:260](../photo_preview_cache.go#L260) `resolvePhotoPreview`, [photo_preview_cache.go:194](../photo_preview_cache.go#L194) `photoPreviewSources` | — | [photo_viewer_failure_test.go:108](../photo_viewer_failure_test.go#L108) `TestPhotoViewerFailureFallbackDoesNotDuplicateOrMaskRetry` | Có thử nguồn thay thế. Chưa thấy gọi lấy tệp cloud sau nguồn cuối cùng. |
| <a id="runtime-34"></a>`619996` | Điều kiện lấy lại nguồn ảnh từ zCloud | [photo_preview_cache.go:260](../photo_preview_cache.go#L260) `resolvePhotoPreview` | — | [photo_timeline_failure_test.go:210](../photo_timeline_failure_test.go#L210) `TestPhotoTimelineOriginalBeforeThumbnail` | Nhánh web của PC có kiểm tra gói dịch vụ và đủ trường định danh tin. Go hiện thử các URL sẵn có trong tin và ảnh đã được người dùng lưu. |
| <a id="continuity-35"></a>`624009` | Rời nhóm · chuyển trạng thái sau khi máy chủ xác nhận | [group_admin.go:2246](../group_admin.go#L2246) `leaveGroupChecked`, [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture` | — | [conversation_delete_replay_test.go:125](../conversation_delete_replay_test.go#L125) `TestLeaveGroupPanelConfirmedSkewedPreviewSDL` | Kiểm tra luồng rời nhóm không gửi thêm lệnh xóa hội thoại lên máy chủ. Việc bỏ bản xem trước và mốc lịch sử trên máy được kiểm tra qua SDL. |
| <a id="sync-72"></a>`624552` | Chọn cách gửi xác nhận đã xem | [outbound_activity.go:735](../outbound_activity.go#L735) `sendReceipts`, [outbound_activity.go:765](../outbound_activity.go#L765) `sendReceiptsV1` | [receipt.go:51](https://github.com/kami2k1/zalo-api/blob/main/receipt.go#L51) `Client.ingestReceiptConfig`, [service_message.go:1069](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1069) `MessageService.MarkSeenV2`, [service_group.go:847](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L847) `GroupService.MarkSeenV2` | [desktop_sync_regression_test.go:161](../desktop_sync_regression_test.go#L161) `TestRestartUnreadAndVisibleGroupSeen`, [desktop_sync_regression_test.go:238](../desktop_sync_regression_test.go#L238) `TestQueueUnreadSeenCollectsAllUnreadStoreMessages` | Chọn theo hội thoại và cờ ack_seen.v2_enable. Go có thể dùng V1 khi thử lại theo cấu hình. |
| <a id="continuity-13"></a>`625030` | Sticker · bộ nhớ đệm từ khóa và chi tiết bộ sticker | [sticker_suggestion.go:158](../sticker_suggestion.go#L158) `stickerSuggestionCache.fetch`, [sticker_suggestion.go:247](../sticker_suggestion.go#L247) `stickerSuggestionOnDraftChanged`, [sticker_suggestion.go:278](../sticker_suggestion.go#L278) `stickerSuggestionPoll`, [stickers.go:3175](../stickers.go#L3175) `hydrateStickerMeta` | — | [sticker_suggestion_recovery_test.go:15](../sticker_suggestion_recovery_test.go#L15) `TestStickerSuggestionCachedKeywordRechecksMissingAnimation`, [sticker_suggestion_recovery_test.go:143](../sticker_suggestion_recovery_test.go#L143) `TestStickerSuggestionRapidTypingAndSwitchCancelsLookup` | Tra lại phần chi tiết còn thiếu mà không gửi lại từ khóa đã có. Không nhận kết quả cũ sau khi người dùng gõ tiếp hoặc chuyển chat. |
| <a id="media-148"></a>`625036` | Thời hạn lưu kết quả gợi ý | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:126](../sticker_suggestion_gif_test.go#L126) `TestStickerSuggestionGIFOnlyAndThreadGuard` | Go giữ cả kết quả chỉ có GIF khi có expired_time, giới hạn cache trong một ngày. |
| <a id="media-157"></a>`625463` | Giữ kiểu ID của nhà cung cấp GIF | [gif_picker.go:180](../gif_picker.go#L180) `parseGIFs`, [sticker_suggestion.go:76](../sticker_suggestion.go#L76) `parseSuggestionGIFs`, [gif_picker.go:2177](../gif_picker.go#L2177) `sendGIF` | [service_message.go:646](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L646) `addGIFContentID`, [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF`, [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF` | [sticker_suggestion_gif_test.go:152](../sticker_suggestion_gif_test.go#L152) `TestGIFProviderIDSurvivesPickerAndHistory`, [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | Chuyển ID của GIF sang contentId khi có giá trị. Kiểm cả đường gửi trực tiếp và nhóm. |
| <a id="media-153"></a>`625513` | Tham số gửi GIF | [sticker_suggestion.go:76](../sticker_suggestion.go#L76) `parseSuggestionGIFs`, [gif_picker.go:2177](../gif_picker.go#L2177) `sendGIF` | [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF`, [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | Gửi normal.url làm ảnh nhỏ và original.url với kích thước gốc. Không gửi gifUrl của ô xem trước. |
| <a id="sync-101"></a>`625941` | Ghim hội thoại · chuẩn hóa đích | [conversation_pins.go:60](../conversation_pins.go#L60) `decodeConversationPins` | [service_conv.go:162](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L162) `ConvService.ListPinned` | [conversation_pins_test.go:16](../conversation_pins_test.go#L16) `TestConversationPinsServerListReplacesBothTabs` | Lọc mã đặc biệt, phân biệt tiền tố nhóm và cá nhân trong phản hồi. |
| <a id="sync-102"></a>`625975` | Ghim hội thoại · cập nhật cả danh sách | — | [service_conv.go:176](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L176) `ConvService.UpdatePinned` | — | JS chuẩn hóa tiền tố, bỏ trùng và gửi kèm phiên bản. Go gọi V2 cho thao tác đơn. |
| <a id="sync-103"></a>`625998` | Ghim hội thoại · điều kiện gửi | [sync.go:2876](../sync.go#L2876) `perform` | [service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [conversation_pins_test.go:83](../conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` | JS kiểm tra enable_sync_pinned và trạng thái mạng. Chưa tìm thấy cờ tương ứng trong Go. |
| <a id="controls-10"></a>`626466` | Xóa hội thoại · phân biệt ranh giới và một tin riêng lẻ | [document_controls.go:42](../document_controls.go#L42) `documentControlIndex.observe` | [model/history_control.go:30](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L30) `DeleteTarget.SinglePrivate` | [document_controls_test.go:184](../document_controls_test.go#L184) `TestMyDocumentsControlMustProveExactScope` | Type 2 và 4 dùng cho hội thoại. Không được dùng chúng như type 1 và 3 để ẩn một tin My Documents. |
| <a id="controls-11"></a>`626642` | My Documents · đối chiếu lệnh xóa trên một thiết bị | [document_controls.go:181](../document_controls.go#L181) `archive.RecordDocumentDeletes`, [internal/inbox/document_control.go:7](../internal/inbox/document_control.go#L7) `Store.ApplyDocumentDelete` | [model/history_control.go:36](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L36) `Message.DeleteTargets` | [document_controls_test.go:214](../document_controls_test.go#L214) `TestMyDocumentsLiveDeleteAndReplayedOriginal`, [document_identity_probe_tuple_test.go:314](../document_identity_probe_tuple_test.go#L314) `TestDocumentIdentityProbeTupleCannotMixElements` | Tách từng phần tử mảng. Kiểm tra người gửi, người nhận, mã tin và mã thiết bị trên cùng phần tử. Giữ nguyên bản ghi đã lưu. |
| <a id="controls-12"></a>`626691` | Thu hồi · không lấy nhầm mã của vỏ lệnh | [internal/inbox/inbox.go:680](../internal/inbox/inbox.go#L680) `Store.Bind` | [client_events.go:314](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L314) `Client.handlePushFrame` | [history_control_test.go:12](https://github.com/kami2k1/zalo-api/blob/main/history_control_test.go#L12) `TestUndoNeverBorrowsEnvelopeClientID` | Khi không có globalMsgId, PC xét cliMsgId trong content kèm người gửi và hội thoại. Core Go không tự thay cliMsgId thiếu bằng mã lệnh. Chưa xác nhận tất cả trường hợp thu hồi chỉ có mã thiết bị. |
| <a id="sync-154"></a>`627370` | Ghim từ thiết bị khác · định tuyến | [sync.go:979](../sync.go#L979) `startNetwork`, [conversation_pins.go:131](../conversation_pins.go#L131) `network.listenConversationPins` | [client_events.go:1144](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1144) `Client.dispatchControlItem`, [handle.go:198](https://github.com/kami2k1/zalo-api/blob/main/handle.go#L198) `Dispatcher.OnControlEvent` | [conversation_pins_test.go:118](../conversation_pins_test.go#L118) `TestConversationPinControlUpdatesAndRejectsOldSignals` | Đăng ký điều khiển pinned_convers và chỉ nhận thao tác update. |
| <a id="sync-6"></a>`627400` | Đồng bộ sau đăng nhập | [phone_transfer.go:3010](../phone_transfer.go#L3010) `PhoneTransferManager.HandleSyncState`, [phone_sync_mode.go:28](../phone_sync_mode.go#L28) `configuredPhoneTransferMode` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl`, [handle.go:206](https://github.com/kami2k1/zalo-api/blob/main/handle.go#L206) `Dispatcher.OnSyncState` | [phone_sync_bootstrap_test.go:25](../phone_sync_bootstrap_test.go#L25) `TestPhoneSyncBootstrapDoesNotWaitForBackupMetadata` | Chọn luồng theo sự kiện và cờ server, không đợi thông tin sao lưu PC. |
| <a id="sync-7"></a>`627405` | V2 · điều hướng sự kiện | [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent`, [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [transfer_batch_test.go:39](../transfer_batch_test.go#L39) `TestV2TypedBatchScopeAndSessionRouting` | transfer_sync2 có cả trạng thái và gói, phải lọc đúng phiên. |
| <a id="sync-155"></a>`627485` | Ghim từ thiết bị khác · mốc thời gian | [conversation_pins.go:91](../conversation_pins.go#L91) `network.loadPinned`, [conversation_pins.go:143](../conversation_pins.go#L143) `network.applyConversationPinUpdate` | [client_events.go:1144](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1144) `Client.dispatchControlItem` | [conversation_pins_test.go:118](../conversation_pins_test.go#L118) `TestConversationPinControlUpdatesAndRejectsOldSignals`, [conversation_pins_test.go:156](../conversation_pins_test.go#L156) `TestConversationPinControlWinsPendingList` | Lọc thông báo cũ theo lần lấy danh sách và thời gian sửa từng hội thoại, bảo toàn tín hiệu đến trong khi chờ. |
| <a id="sync-156"></a>`627495` | Ghim từ thiết bị khác · áp dụng tại máy | [conversation_pins.go:143](../conversation_pins.go#L143) `network.applyConversationPinUpdate`, [internal/inbox/pins.go:11](../internal/inbox/pins.go#L11) `Store.Pin` | [client_events.go:1144](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1144) `Client.dispatchControlItem` | [conversation_pins_test.go:118](../conversation_pins_test.go#L118) `TestConversationPinControlUpdatesAndRejectsOldSignals` | Tách tiền tố g và u, xử lý ghim hoặc bỏ ghim mà không gửi yêu cầu sửa ngược lại. |
| <a id="cycle31b-14"></a>`627609` | Nhóm chung · cập nhật thành viên ngay cả khi không chọn nhóm | [profile_extra.go:98](../profile_extra.go#L98) `network.applyPeerMembership`, [profile_extra.go:117](../profile_extra.go#L117) `network.updatePeerMembership`, [profile_extra.go:287](../profile_extra.go#L287) `network.presentPeerGroups` | [client_events.go:1112](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1112) `Client.dispatchControlItem` | [profile_extra_test.go:113](../profile_extra_test.go#L113) `TestPeerExtraMembershipAndBatchedUpdates` | Đối chiếu thay đổi thành viên theo ID. Khi chính mình rời, bỏ nhóm khỏi các hồ sơ đã lưu. Khi người khác rời chỉ thay kết quả của người đó. |
| <a id="cycle31b-12"></a>`627669` | Nhóm · hai cách viết mã nhóm trong thông báo | [activity.go:82](../activity.go#L82) `network.listenActivity` | [client_events.go:1112](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1112) `Client.dispatchControlItem` | [group_control_pc_test.go:55](https://github.com/kami2k1/zalo-api/blob/main/group_control_pc_test.go#L55) `TestPCGroupRemovalUsesGroupIDAlias` | Ưu tiên groupId rồi đến group_id ở thông báo nhóm. Giữ riêng thời điểm, người thao tác và danh sách thành viên bị tác động của từng lệnh. |
| <a id="cycle31b-13"></a>`627682` | Nhóm · bị gỡ khỏi nhóm trên thiết bị khác | [activity.go:82](../activity.go#L82) `network.listenActivity`, [activity.go:476](../activity.go#L476) `network.activityTick`, [group_admin.go:2267](../group_admin.go#L2267) `removeGroupFromSidebar` | [client_events.go:1112](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1112) `Client.dispatchControlItem` | [group_member_pc_test.go:10](../group_member_pc_test.go#L10) `TestPCRemoveMemberDetachesOnlySelf`, [group_policy_test.go:159](../group_policy_test.go#L159) `TestLeaveOnlyAffectsTheMemberWhoLeft` | remove_member, leave và block_member kiểm tra updateMembers. Chỉ rời giao diện khi người bị gỡ là chính mình. Không gỡ nhóm của người quản trị thực hiện thao tác. |
| <a id="controls-13"></a>`628765` | Xóa tin · giữ riêng phạm vi xóa cho mọi người | [document_controls.go:42](../document_controls.go#L42) `documentControlIndex.observe`, [document_controls.go:87](../document_controls.go#L87) `archive.hiddenHistoryRow` | [model/history_control.go:36](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L36) `Message.DeleteTargets`, [model/history_control.go:30](https://github.com/kami2k1/zalo-api/blob/main/model/history_control.go#L30) `DeleteTarget.SinglePrivate` | [document_controls_test.go:184](../document_controls_test.go#L184) `TestMyDocumentsControlMustProveExactScope`, [model/history_control_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/model/history_control_test.go#L8) `TestHistoryControlKeepsDisplayableDeletionAndArrayScope` | Không coi xóa cho mọi người là xóa riêng trên máy. Khi phạm vi hoặc danh tính mâu thuẫn, giữ tin gốc. |
| <a id="continuity-37"></a>`628858` | Kho phương tiện · áp dụng trạng thái xóa khi ghép ảnh | [library.go:1544](../library.go#L1544) `loadThreadMediaPreviews`, [library.go:1582](../library.go#L1582) `loadMediaStorePage`, [photo_source_continuity.go:12](../photo_source_continuity.go#L12) `mergeHistoryCopy` | — | [photo_source_continuity_test.go:51](../photo_source_continuity_test.go#L51) `TestPhotoContinuityArchiveAndPanel`, [photo_source_continuity_test.go:114](../photo_source_continuity_test.go#L114) `TestPhotoContinuityPanelHonorsLiveRemoval`, [photo_source_continuity_test.go:161](../photo_source_continuity_test.go#L161) `TestPhotoContinuityTombstonesAndConflicts` | Các ca thử Go thay đổi thứ tự bản ở kho và bản đang xem, giữ nguồn HD khi còn hiệu lực và loại ảnh đã xóa, thu hồi hoặc hết hạn trước khi hiển thị. |
| <a id="continuity-12"></a>`628885` | Kho ảnh · tận dụng địa chỉ HD mới nhận | [photo_viewer_refresh.go:26](../photo_viewer_refresh.go#L26) `photoViewer.refreshPhotoSources`, [photo_viewer.go:872](../photo_viewer.go#L872) `photoViewer.startPhotoRequest` | — | [photo_viewer_refresh_test.go:84](../photo_viewer_refresh_test.go#L84) `TestPhotoViewerRetryNewPanelHDSourceSDL` | Nguồn trong kho có thể khác nguồn lúc mở ảnh. Khi thử lại, Go tra lại cùng bản ghi và giữ chú thích cùng thứ tự dải ảnh. |
| <a id="refresh-14"></a>`628885` | Kho ảnh · đọc mã tin và các nguồn ảnh | [library.go:383](../library.go#L383) `parseServerMediaItems`, [library.go:697](../library.go#L697) `refreshLibraryPhoto` | — | [library_refresh_test.go:23](../library_refresh_test.go#L23) `libraryPhotoPair`, [library_refresh_test.go:152](../library_refresh_test.go#L152) `TestLibraryPhotoPreservesIndependentOriginalURL`, [photo_placeholder_test.go:18](../photo_placeholder_test.go#L18) `TestPhotoInlineEnvelopeAndAlbum` | PC đọc mã tin toàn cục, mã máy gửi, previewThumb và thumb_url, dùng src_url cho ảnh chính. Go cũng giữ các mức bổ sung nếu máy chủ gửi riêng HD và gốc. |
| <a id="continuity-36"></a>`628935` | Ảnh · ghép nguồn từ trang chat và kho phương tiện | [sync.go:436](../sync.go#L436) `mergeHistory`, [photo_source_continuity.go:12](../photo_source_continuity.go#L12) `mergeHistoryCopy`, [photo_source_continuity.go:46](../photo_source_continuity.go#L46) `fillMissingPhotoSources`, [library.go:768](../library.go#L768) `mergeLibraryItems` | — | [photo_source_continuity_test.go:26](../photo_source_continuity_test.go#L26) `TestPhotoContinuityHistoryAndGallery`, [photo_source_continuity_test.go:83](../photo_source_continuity_test.go#L83) `TestPhotoContinuityWrappedPayload`, [photo_source_continuity_test.go:97](../photo_source_continuity_test.go#L97) `TestPhotoContinuityRepeatedSourceAndHDOnly` | PC có thể chuyển từ bản ghi kho sang dữ liệu hiển thị. Go chỉ thêm nguồn còn thiếu cho cùng tin và cùng ảnh. Không thay địa chỉ đang có bằng bản cũ. |
| <a id="desktop-107"></a>`629948` | Chuyển yêu cầu chia sẻ màn hình cá nhân sang API | [calls.go:276](../calls.go#L276) `zaloCallTransport.RequestShareScreen` | [service_call.go:466](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L466) `CallService.RequestShareScreen` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Lớp chuyển tiếp giữa xử lý cuộc gọi và API. |
| <a id="desktop-108"></a>`629969` | Chuyển yêu cầu chia sẻ màn hình nhóm sang API | [calls.go:315](../calls.go#L315) `zaloCallTransport.GroupCallShareScreen` | [service_call.go:430](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L430) `CallService.GroupCallShareScreen` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Đã nối đường chuyển tiếp. Test nhóm có phạm vi rộng hơn lệnh chia sẻ. |
| <a id="cycle31b-22"></a>`630912` | Ghim · sự kiện cập nhật khi cửa sổ chính đã chuyển chat | [popout_pins.go:120](../popout_pins.go#L120) `refreshPopoutPins`, [popout_pins.go:131](../popout_pins.go#L131) `refreshDirectPopoutPins`, [popout_pins.go:101](../popout_pins.go#L101) `applyTimelinePins` | [service_board.go:588](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L588) `BoardService.ListFriendBoard` | [popout_pins_test.go:271](../popout_pins_test.go#L271) `TestPopoutPinsPerThreadRoutingAndControls`, [popout_pins_test.go:383](../popout_pins_test.go#L383) `TestPopoutPinsMutationWhileMainElsewhere` | Làm mới theo ID hội thoại, không áp phản hồi cho cửa sổ khác hay tài khoản đã thoát. |
| <a id="sync-106"></a>`630912` | Tin ghim · đọc danh sách chủ đề | [shared_board.go:1692](../shared_board.go#L1692) `pinSnapshot`, [shared_board.go:2615](../shared_board.go#L2615) `fetchPinTopics` | [service_board.go:70](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L70) `BoardService.ListPins` | [pinned_message_parity_test.go:242](../pinned_message_parity_test.go#L242) `TestPinnedMessageMissingTopicNeverFallsBackToLabelOrIndex`, [board_calendar_test.go:1056](../board_calendar_test.go#L1056) `TestBoardTabsAndPinSheetUI` | JS xử lý mảng topics và chuẩn hóa ảnh thu nhỏ cho một số định dạng. |
| <a id="sync-93"></a>`631122` | Phân luồng xóa hội thoại | [actions.go:2917](../actions.go#L2917) `deleteConversationAction`, [conversation_delete.go:20](../conversation_delete.go#L20) `deleteConversationRemote`, [conversation_delete.go:80](../conversation_delete.go#L80) `confirmConversationDeletion` | [service_message.go:987](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L987) `MessageService.DeleteConversationAt`, [service_group.go:785](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L785) `GroupService.DeleteConversationAt` | [conversation_delete_test.go:15](../conversation_delete_test.go#L15) `TestDeleteConversationThroughConfirmationAndTransport` | Chọn nhóm hoặc cá nhân theo đích, kèm mốc xóa và mã yêu cầu. |
| <a id="viewer-34"></a>`635417` | Quyền thao tác ở thanh công cụ khi ảnh lỗi | [photo_viewer.go:2010](../photo_viewer.go#L2010) `photoViewer.toolbar` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Lỗi ảnh ảnh hưởng xoay, phóng, OCR và cảm xúc. Quyền lưu và chia sẻ còn phụ thuộc nguồn mở và chính sách bảo vệ nội dung. |
| <a id="viewer-35"></a>`635732` | Tính khung của nhánh trình ảnh mới | [photo_viewer_layout.go:21](../photo_viewer_layout.go#L21) `fitViewerImage` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Khi bật thành phần mới, giữ ảnh nhỏ vừa khung, tính ảnh xoay theo chiều tương ứng, làm tròn kích thước chẵn và căn giữa. |
| <a id="viewer-36"></a>`635888` | Thời hạn tải ảnh ở thành phần mới | [photo_viewer_layout.go:11](../photo_viewer_layout.go#L11) `viewerLoadTimeout` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Nhánh bật cờ mới cũng gọi báo lỗi sau 30 giây chờ và dọn bộ hẹn giờ khi rời ảnh. |
| <a id="viewer-37"></a>`636116` | Giới hạn phóng khi bật trình ảnh mới | [photo_viewer.go:1947](../photo_viewer.go#L1947) `photoViewer.maxZoom` | — | [media_library_test.go:120](../media_library_test.go#L120) `TestPhotoViewerZoomPanRotateResetAndEsc` | Cận trên lấy số lớn hơn giữa 5 và tỉ lệ chiều rộng tự nhiên trên chiều rộng vừa khung. Đây là nhánh tùy chọn. |
| <a id="viewer-38"></a>`636258` | Nguồn lớn khi bật trình ảnh mới | [photo_viewer.go:179](../photo_viewer.go#L179) `photoEntry.fetchURL`, [photo_viewer.go:1808](../photo_viewer.go#L1808) `viewerDownloadedPath` | — | [photo_viewer_failure_test.go:108](../photo_viewer_failure_test.go#L108) `TestPhotoViewerFailureFallbackDoesNotDuplicateOrMaskRetry` | Thành phần mới chọn giữa oriUrl và cloudUrl theo nguồn mở, cùng thông tin phục hồi từ tệp cục bộ. |
| <a id="viewer-39"></a>`636327` | Trạng thái tải ở thành phần ảnh mới | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch`, [photo_viewer.go:1500](../photo_viewer.go#L1500) `pollPhotoLocked`, [photo_viewer.go:2571](../photo_viewer.go#L2571) `photoViewer.draw` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Nhánh mới dùng chế độ tải ngay, tắt lớp ảnh nhỏ và cho thử lại khi có mạng. |
| <a id="viewer-40"></a>`636342` | Vùng báo lỗi của thành phần ảnh mới | [photo_viewer_layout.go:39](../photo_viewer_layout.go#L39) `photoViewer.retryTarget` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Cùng cho thử lại thủ công, dùng khung tối thiểu 200 × 200 px và tách cảnh báo hết hạn. |
| <a id="viewer-41"></a>`636827` | Phần dành cho thanh bên khi tính khung | [photo_viewer_layout.go:17](../photo_viewer_layout.go#L17) `viewerFitBounds` | — | [photo_viewer_parity_test.go:93](../photo_viewer_parity_test.go#L93) `TestViewerNoImplicitUpscaleSDL` | Đường xem trong hội thoại truyền 160 px cho phần trừ theo chiều ngang. Hằng này không đồng nghĩa với chiều rộng nền thanh bên. |
| <a id="cycle31b-35"></a>`636850` | Trình ảnh · hàng đợi và giới hạn tài nguyên | [photo_viewer.go:1244](../photo_viewer.go#L1244) `photoViewer.collectRailThumbs`, [photo_viewer.go:1099](../photo_viewer.go#L1099) `photoViewer.railPreview` | — | [photo_viewer_identity_test.go:73](../photo_viewer_identity_test.go#L73) `TestViewerIdentityRailPromotesInFlightImage`, [photo_viewer_identity_test.go:101](../photo_viewer_identity_test.go#L101) `TestViewerIdentityRailReusesOriginal`, [photo_viewer_identity_test.go:200](../photo_viewer_identity_test.go#L200) `TestViewerIdentitySliderNeverDropsAnEvictionKeySDL` | Dùng lượt tải HD đang chạy và ảnh gốc có sẵn, theo dõi đủ khóa texture để thu hồi đúng thứ tự. Giới hạn cache cụ thể là lựa chọn của trình vẽ Go. |
| <a id="viewer-42"></a>`636853` | Chọn trình chơi ảnh và video | [photo_viewer.go:562](../photo_viewer.go#L562) `openPhotoVideo`, [photo_viewer.go:742](../photo_viewer.go#L742) `photoViewer.startVideo` | — | [photo_viewer_regression_test.go:18](../photo_viewer_regression_test.go#L18) `TestVideoAlbumPlayableWithoutPoster` | Video hoặc cấu hình tắt trình ảnh mới đi qua JU13.e. Trình ảnh mới chỉ dùng cho ảnh khi cờ được bật. |
| <a id="viewer-43"></a>`637185` | Chuyển ảnh bằng phím mũi tên | [photo_viewer.go:3214](../photo_viewer.go#L3214) `photoViewer.keyWithMods`, [photo_viewer.go:3295](../photo_viewer.go#L3295) `photoViewer.keyWithMods` | — | [ptv_p6c_test.go:366](../ptv_p6c_test.go#L366) `TestPTVP6CShortcutsShiftRCtrlCCtrlWArrowUpDownAndCenterZoom` | Phím lên và trái chọn ảnh trước, xuống và phải chọn ảnh kế. PC bỏ qua khi hộp chia sẻ đang hiện. |
| <a id="cycle31b-34"></a>`637375` | Trình ảnh · không dùng nhầm ảnh lớn khi trùng ảnh nhỏ | [photo_viewer.go:1099](../photo_viewer.go#L1099) `photoViewer.railPreview`, [photo_viewer.go:984](../photo_viewer.go#L984) `photoViewer.setPixels` | — | [photo_viewer_identity_test.go:53](../photo_viewer_identity_test.go#L53) `TestViewerIdentityNeighborCannotBorrowSelectedPixels`, [photo_viewer_identity_test.go:114](../photo_viewer_identity_test.go#L114) `TestViewerIdentityRapidSwitchPixelsSDL` | So khớp ảnh theo tin và mục, thay vì dùng riêng đường dẫn thumbnail. SDL kiểm tra pixel sau nhiều lần chuyển giữa hai ảnh có nền trong suốt. |
| <a id="viewer-44"></a>`637409` | Chọn ảnh từ dải bên | [photo_viewer.go:2892](../photo_viewer.go#L2892) `photoViewer.hitRailEntry`, [photo_viewer.go:3122](../photo_viewer.go#L3122) `photoViewer.click` | — | [media_library_test.go:211](../media_library_test.go#L211) `TestPhotoViewerAlbumAndTimelineNavigation` | Vùng dải bên chọn ảnh theo mã tin trong hội thoại, độc lập với cờ ảnh đang được hiển thị. |
| <a id="controls-16"></a>`643990` | My Documents · tác động của gộp tin lên cuộn hai chiều | [document_view_duplicates.go:18](../document_view_duplicates.go#L18) `documentViewWindow`, [document_view_duplicates.go:192](../document_view_duplicates.go#L192) `documentView.prepare`, [timeline.go:4256](../timeline.go#L4256) `groupView.drawChat` | — | [document_view_duplicates_test.go:268](../document_view_duplicates_test.go#L268) `TestDocumentViewCrossArchiveBoundarySDL`, [document_scroll_test.go:48](../document_scroll_test.go#L48) `checkDocumentWheelSDL` | Tra lân cận khi bản tạm sát mép trang. Không thay đổi nội dung gốc hay bỏ qua tin xen giữa hai bản. Giới hạn đọc thêm 64 dòng. |
| <a id="controls-17"></a>`644078` | My Documents · giữ bản cục bộ khi chưa xác nhận có bản thay thế | [document_view_duplicates.go:141](../document_view_duplicates.go#L141) `documentMediaPair`, [document_view_duplicates.go:18](../document_view_duplicates.go#L18) `documentViewWindow` | — | [document_view_duplicates_test.go:100](../document_view_duplicates_test.go#L100) `TestDocumentViewRejectsAmbiguousOrIneligibleRows`, [document_view_duplicates_test.go:305](../document_view_duplicates_test.go#L305) `TestDocumentViewWindowKeepsAdjacentAmbiguity` | Ưu tiên không mất tin khi thiếu mã, nhiều đích có thể khớp, thông tin ghim hoặc trích dẫn khác nhau. |
| <a id="controls-14"></a>`644085` | My Documents · ẩn tin đã xóa trước khi dựng khung chat | [archive.go:1241](../archive.go#L1241) `archive.windowLimit`, [document_controls.go:108](../document_controls.go#L108) `archive.prepareDocumentView`, [archive_directory.go:318](../archive_directory.go#L318) `archive.restoreDirectoryRows`, [outbox.go:1176](../outbox.go#L1176) `network.restoreOutbox` | — | [document_controls_test.go:111](../document_controls_test.go#L111) `TestMyDocumentsExistingControlsAreViewOnlyAndReturnToLedger`, [document_controls_test.go:19](../document_controls_test.go#L19) `checkDocumentProjectionReadOnly` | Go giữ nội dung gốc trong kho, bỏ vỏ lệnh khi dựng trang và khi khôi phục xác nhận gửi. Đối chiếu trang thô với các ID hiển thị để phát hiện lọc nhầm. |
| <a id="sync-80"></a>`650532` | Danh sách nhóm hiện tại | [directory.go:198](../directory.go#L198) `loadGroups`, [transfer_identity.go:194](../transfer_identity.go#L194) `zaloTransferAPI.groupDirectorySince` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [group_unavailable_test.go:79](../group_unavailable_test.go#L79) `TestUnavailableGroupStartupChecksMissingPreviewOnly`, [group_unavailable_test.go:219](../group_unavailable_test.go#L219) `TestUnavailableGroupArrivesAfterDirectoryScan` | getlg/v4 được dùng để đối chiếu tư cách thành viên. |
| <a id="sync-81"></a>`650541` | Nạp thông tin nhiều nhóm | [directory.go:291](../directory.go#L291) `loadGroups`, [transfer_identity.go:233](../transfer_identity.go#L233) `zaloTransferAPI.groupDirectorySince` | [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [group_unavailable_test.go:169](../group_unavailable_test.go#L169) `TestUnavailableGroupNameLookupDoesNotGateMembership` | getmg-v2 nhận map mã nhóm và phiên bản. |
| <a id="continuity-34"></a>`650555` | Rời nhóm · kích thước trang và dữ liệu không đầy đủ | [group_leave.go:177](../group_leave.go#L177) `departureGroupInfo`, [group_leave.go:322](../group_leave.go#L322) `showGroupDeparture` | — | [group_leave_pages_test.go:10](../group_leave_pages_test.go#L10) `TestLeaveOwnerPagedSuccessorAndRevalidation` | Mỗi lượt lấy 100 thành viên. Bài kiểm tra gồm danh sách trùng, thiếu trang, bot, phó nhóm và phiên bản thay đổi. Không lặp lệnh ghi khi máy chủ trả 112. |
| <a id="cycle31b-32"></a>`650649` | Thư viện · loại ảnh thuộc nhóm khác trong cùng trang | [library.go:405](../library.go#L405) `parseServerMediaForRequest`, [library.go:389](../library.go#L389) `mediaStoreRowGroup`, [library.go:882](../library.go#L882) `mediaStoreTargetID` | [service_file.go:946](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L946) `FileService.ListConversationMedia`, [service_file.go:957](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L957) `FileService.PreviewMediaStore` | [library_thread_test.go:50](../library_thread_test.go#L50) `TestLibraryMediaThreadScope`, [library_thread_test.go:79](../library_thread_test.go#L79) `TestLibraryMediaThreadMissingAndForeign`, [library_thread_test.go:114](../library_thread_test.go#L114) `TestLibraryMediaThreadCloudUsesSendToMe` | Đối chiếu mã hội thoại của yêu cầu với group_id trên từng bản ghi. Tách trường owner_id và dùng đúng sendToMe của tài khoản cho My Documents. |
| <a id="media-68"></a>`650756` | Danh sách hiệu ứng sticker | [stickers.go:3625](../stickers.go#L3625) `fetchStickerCatalogStateFullCore` | [service_sticker.go:344](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L344) `StickerService.ListEffects` | [emoji_sticker_test.go:717](../emoji_sticker_test.go#L717) `TestStickerCoreSendAndServiceRoutes` | Tải danh sách hiệu ứng, tách khỏi thông tin từng sticker. |
| <a id="media-57"></a>`650774` | Danh sách bộ sticker V2 | [stickers.go:3590](../stickers.go#L3590) `fetchStickerCategoriesV2WithClient` | [service_sticker.go:36](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L36) `StickerService.ListCategoriesV2` | [emoji_sticker_test.go:1025](../emoji_sticker_test.go#L1025) `TestFetchStickerCategoriesV2DataURLAndPersonalizedCates` | Gọi danh sách bộ và đọc dữ liệu chỉ mục trả về. |
| <a id="media-58"></a>`650794` | Chi tiết một sticker | [stickers.go:3175](../stickers.go#L3175) `hydrateStickerMeta` | [service_sticker.go:101](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L101) `StickerService.GetDetail` | [emoji_sticker_test.go:717](../emoji_sticker_test.go#L717) `TestStickerCoreSendAndServiceRoutes` | Bổ sung thông tin ảnh khi mục ban đầu chưa đủ dữ liệu. |
| <a id="media-59"></a>`650804` | Chi tiết sticker trong bộ | [stickers.go:3796](../stickers.go#L3796) `fetchStickerPackItemsCore`, [stickers.go:3840](../stickers.go#L3840) `fetchStickerPackDetailCore` | [service_sticker.go:149](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L149) `StickerService.GetCategoryStickerDetail` | [sticker_r3_test.go:342](../sticker_r3_test.go#L342) `TestStickerTimelineHoverReplayType1WebPDispose11284AndAllowlist` | Đầu lấy chi tiết theo bộ dùng lệnh 11284. |
| <a id="media-60"></a>`650814` | Từ điển gợi ý khi gõ | [sticker_suggestion.go:27](../sticker_suggestion.go#L27) `parseStickerDictionary`, [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:232](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L232) `StickerService.SuggestKeywords` | [sticker_suggestion_test.go:28](../sticker_suggestion_test.go#L28) `TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches` | Đọc trước từ khóa hợp lệ để đối chiếu văn bản đang soạn. |
| <a id="media-61"></a>`650821` | Tìm sticker theo từ khóa đang soạn | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch`, [sticker_suggestion.go:278](../sticker_suggestion.go#L278) `stickerSuggestionPoll` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_test.go:125](../sticker_suggestion_test.go#L125) `TestStickerSuggestionDebounceAndStaleResultGuard`, [sticker_suggestion_test.go:28](../sticker_suggestion_test.go#L28) `TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches` | JS điều khiển guggy theo cấu hình. Core hiện đặt 0, cả hai yêu cầu gif bằng 1. |
| <a id="media-62"></a>`650835` | Liên kết Tenor với sticker | — | [service_sticker.go:373](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L373) `StickerService.TenorMapping` | — | Core có lệnh lấy ánh xạ. Chưa tìm thấy điểm gọi ở UI. |
| <a id="media-154"></a>`651004` | Mã nội dung khi gửi GIF | [gif_picker.go:2177](../gif_picker.go#L2177) `sendGIF` | [service_message.go:646](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L646) `addGIFContentID`, [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF`, [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | Core chép contentId khi có ID của nhà cung cấp. Giữ nguyên kiểu số hoặc chuỗi và bỏ trường khi gửi chỉ bằng URL. |
| <a id="media-100"></a>`651018` | Gửi GIF trong cuộc trò chuyện | [gif_picker.go:2177](../gif_picker.go#L2177) `sendGIF` | [service_group.go:499](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L499) `GroupService.SendGIF`, [service_message.go:665](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L665) `MessageService.SendGIF` | [gif_test.go:849](../gif_test.go#L849) `TestGIFParseCategoriesDictsAndSendPreservingDimensions` | Đường gửi tách theo hội thoại nhóm hay cá nhân. |
| <a id="media-101"></a>`651034` | Danh mục GIF | [gif_picker.go:750](../gif_picker.go#L750) `gifPickerController.loadCategories` | [service_sticker.go:415](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L415) `StickerService.GiphyCategories` | [gif_test.go:849](../gif_test.go#L849) `TestGIFParseCategoriesDictsAndSendPreservingDimensions` | Danh mục được lấy riêng với các GIF trong từng danh mục. |
| <a id="media-102"></a>`651047` | Tải GIF theo danh mục | [gif_picker.go:803](../gif_picker.go#L803) `gifPickerController.selectCategory`, [gif_picker.go:631](../gif_picker.go#L631) `gifPickerController.startRequest` | [service_sticker.go:445](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L445) `StickerService.GiphyGIFs` | [gif_test.go:1058](../gif_test.go#L1058) `TestGIFPanelSDLRenderAndInteraction` | Chuyển tab và chọn nội dung theo danh mục. |
| <a id="media-103"></a>`651061` | Tải GIF thịnh hành | [gif_picker.go:728](../gif_picker.go#L728) `gifPickerController.loadTrending`, [gif_picker.go:631](../gif_picker.go#L631) `gifPickerController.startRequest` | [service_sticker.go:461](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L461) `StickerService.GiphyTrending` | [gif_test.go:1058](../gif_test.go#L1058) `TestGIFPanelSDLRenderAndInteraction` | Tải khi hiển thị nội dung mặc định. |
| <a id="media-104"></a>`651074` | Tìm GIF theo từ khóa | [gif_picker.go:735](../gif_picker.go#L735) `gifPickerController.loadQuery`, [gif_picker.go:631](../gif_picker.go#L631) `gifPickerController.startRequest` | [service_sticker.go:477](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L477) `StickerService.GiphySearch` | [gif_test.go:266](../gif_test.go#L266) `TestGIFOutOfOrderSearchCancellation` | Có kiểm thử phản hồi về sai thứ tự. |
| <a id="media-105"></a>`651087` | Lấy GIF theo mã từ điển | [gif_picker.go:631](../gif_picker.go#L631) `gifPickerController.startRequest` | [service_sticker.go:507](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L507) `StickerService.GiphyGIFsByDict` | [gif_test.go:849](../gif_test.go#L849) `TestGIFParseCategoriesDictsAndSendPreservingDimensions` | Tách đường tra từ điển khỏi tìm văn bản tự do. |
| <a id="sync-73"></a>`651125` | Đã xem · chat cá nhân | [read_view.go:120](../read_view.go#L120) `network.readPresentedChat`, [outbound_activity.go:746](../outbound_activity.go#L746) `sendReceipts` | [service_message.go:1069](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1069) `MessageService.MarkSeenV2` | [read_view_test.go:22](../read_view_test.go#L22) `TestReadOnlyAfterFocusedPresentation`, [read_view_test.go:178](../read_view_test.go#L178) `TestRestoredChatWaitsForUserInteractionBeforeSeen` | Route message/seenv2 được tách khỏi thao tác đọc mốc. |
| <a id="sync-74"></a>`651173` | Đã xem · nhóm | [read_view.go:142](../read_view.go#L142) `network.focusedSeenView`, [outbound_activity.go:750](../outbound_activity.go#L750) `sendReceipts` | [service_group.go:847](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L847) `GroupService.MarkSeenV2` | [desktop_sync_regression_test.go:161](../desktop_sync_regression_test.go#L161) `TestRestartUnreadAndVisibleGroupSeen` | Route group/seenv2 dùng cho tin nhóm đang hiển thị. |
| <a id="desktop-109"></a>`651397` | Tìm bạn bằng tên người dùng | [contact_center.go:240](../contact_center.go#L240) `lookupContact`, [links.go:757](../links.go#L757) `zaloLinkRouterAdapter.SearchByUsername` | [service_friend.go:142](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L142) `FriendService.SearchByUsername` | [input_p1_test.go:570](../input_p1_test.go#L570) `TestP1SocialDialogAndContactCenterSearch` | Khớp GET và mã 10004. |
| <a id="sync-91"></a>`651453` | Rời nhóm · hợp đồng 26.12.20 | [group_leave.go:322](../group_leave.go#L322) `showGroupDeparture`, [group_leave.go:444](../group_leave.go#L444) `departureError` | [service_group.go:1434](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1434) `GroupService.Leave` | [group_leave_test.go:18](../group_leave_test.go#L18) `TestGroupLeaveFromPanelAndRestart`, [group_departure_live_test.go:41](../group_departure_live_test.go#L41) `TestLiveGroupDeparturePreviewReadOnly` | Lệnh 11189 gửi grids dạng mảng, imei, silent và language. Kiểm tra trực tiếp chỉ mở hộp xác nhận. |
| <a id="media-54"></a>`651990` | Gửi video qua API chuyển tiếp | [attachment.go:442](../attachment.go#L442) `sendAttachment` | [service_file.go:671](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L671) `FileService.SendVideo` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Core chọn đường chuyển tiếp theo loại hội thoại. |
| <a id="media-55"></a>`652124` | Gửi ảnh trực tiếp | [attachment.go:500](../attachment.go#L500) `sendAttachment` | [service_file.go:369](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L369) `FileService.SendPhotoDirect` | [media_library_test.go:414](../media_library_test.go#L414) `TestAttachmentRoutingAndMD5Checksum` | Nhóm dùng sendpt, chat cá nhân dùng photo. |
| <a id="media-69"></a>`652261` | Chi tiết hiệu ứng sticker | [stickers.go:3918](../stickers.go#L3918) `fetchStickerEffectCore` | [service_sticker.go:358](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L358) `StickerService.GetEffect` | [emoji_sticker_test.go:717](../emoji_sticker_test.go#L717) `TestStickerCoreSendAndServiceRoutes` | Đối chiếu điểm lấy hiệu ứng riêng. |
| <a id="desktop-110"></a>`652383` | Lấy thông tin máy chủ trước khi gọi | [calls.go:242](../calls.go#L242) `zaloCallTransport.DialMediaCall` | [service_call.go:368](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L368) `CallService.GetServerInfo`, [call_media.go:475](https://github.com/kami2k1/zalo-api/blob/main/call_media.go#L475) `CallService.DialMediaCall` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11300. |
| <a id="desktop-111"></a>`652392` | Gửi yêu cầu gọi | [calls.go:242](../calls.go#L242) `zaloCallTransport.DialMediaCall` | [service_call.go:372](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L372) `CallService.SendRequest`, [call_media.go:631](https://github.com/kami2k1/zalo-api/blob/main/call_media.go#L631) `CallService.DialMediaCall` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11301. |
| <a id="desktop-112"></a>`652410` | Báo đang đổ chuông | [calls.go:248](../calls.go#L248) `zaloCallTransport.NotifyIncomingRinging` | [service_call.go:376](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L376) `CallService.SendRingRing`, [call_media_callee.go:47](https://github.com/kami2k1/zalo-api/blob/main/call_media_callee.go#L47) `CallService.NotifyIncomingRinging` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11302. |
| <a id="desktop-113"></a>`652418` | Trả lời cuộc gọi | [calls.go:245](../calls.go#L245) `zaloCallTransport.AcceptMediaCall` | [service_call.go:386](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L386) `CallService.Answer`, [call_media_callee.go:195](https://github.com/kami2k1/zalo-api/blob/main/call_media_callee.go#L195) `CallService.AcceptMediaCall` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11303. |
| <a id="desktop-114"></a>`652427` | Xác nhận đã nhận phản hồi cuộc gọi | [calls.go:242](../calls.go#L242) `zaloCallTransport.DialMediaCall` | [service_call.go:390](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L390) `CallService.AnswerAck`, [call_media.go:994](https://github.com/kami2k1/zalo-api/blob/main/call_media.go#L994) `MediaCallSession.handleCallSignal` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11304. |
| <a id="desktop-115"></a>`652435` | Hủy cuộc gọi | [calls.go:251](../calls.go#L251) `zaloCallTransport.CancelCall` | [service_call.go:394](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L394) `CallService.SendCancel`, [service_call.go:215](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L215) `CallService.CancelCall` | [calls_test.go:493](../calls_test.go#L493) `TestCallIncomingRejectCancelTimeoutAndBusy` | Khớp đường dẫn và mã lệnh 11305. |
| <a id="desktop-116"></a>`652443` | Kết thúc cuộc gọi | [calls.go:254](../calls.go#L254) `zaloCallTransport.EndCall` | [service_call.go:398](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L398) `CallService.SendFinish`, [service_call.go:225](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L225) `CallService.EndCall` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11306. |
| <a id="desktop-117"></a>`652451` | Yêu cầu giữ cuộc gọi | [calls.go:261](../calls.go#L261) `zaloCallTransport.HoldReq` | [service_call.go:402](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L402) `CallService.HoldReq` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Khớp đường dẫn và mã lệnh 11307. |
| <a id="desktop-118"></a>`652459` | Phản hồi giữ cuộc gọi | [calls.go:264](../calls.go#L264) `zaloCallTransport.HoldResp` | [service_call.go:406](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L406) `CallService.HoldResp` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Khớp đường dẫn và mã lệnh 11308. |
| <a id="desktop-119"></a>`652467` | Yêu cầu tiếp tục cuộc gọi | [calls.go:267](../calls.go#L267) `zaloCallTransport.UnholdReq` | [service_call.go:410](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L410) `CallService.UnholdReq` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Khớp đường dẫn và mã lệnh 11309. |
| <a id="desktop-120"></a>`652475` | Phản hồi tiếp tục cuộc gọi | [calls.go:270](../calls.go#L270) `zaloCallTransport.UnholdResp` | [service_call.go:414](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L414) `CallService.UnholdResp` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Khớp đường dẫn và mã lệnh 11310. |
| <a id="desktop-121"></a>`652483` | Ghi nhận kết thúc cuộc gọi | [calls.go:279](../calls.go#L279) `zaloCallTransport.LogEndCall` | [service_call.go:418](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L418) `CallService.LogEndCall` | [calls_test.go:380](../calls_test.go#L380) `TestCallStateMachine1v1OutgoingAndIncoming` | Khớp đường dẫn và mã lệnh 11311. |
| <a id="desktop-122"></a>`652491` | Xin phiên gọi nhóm | [calls.go:242](../calls.go#L242) `zaloCallTransport.DialMediaCall` | [service_call.go:438](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L438) `CallService.GroupCallRequest`, [call_media.go:386](https://github.com/kami2k1/zalo-api/blob/main/call_media.go#L386) `CallService.DialMediaCall` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12433. |
| <a id="desktop-123"></a>`652500` | Bắt đầu cuộc gọi nhóm | [calls.go:242](../calls.go#L242) `zaloCallTransport.DialMediaCall` | [service_call.go:442](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L442) `CallService.GroupCallStart`, [call_media.go:588](https://github.com/kami2k1/zalo-api/blob/main/call_media.go#L588) `CallService.DialMediaCall` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12434. |
| <a id="desktop-124"></a>`652509` | Mời thêm thành viên cuộc gọi | [calls.go:291](../calls.go#L291) `zaloCallTransport.GroupCallInvite` | [service_call.go:446](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L446) `CallService.GroupCallInvite` | [calls_p6c_test.go:461](../calls_p6c_test.go#L461) `TestCallsP6CLiveGroupInviteRosterHideMemberAndAudioDeviceHelpers` | Khớp đường dẫn và mã lệnh 12435. |
| <a id="desktop-125"></a>`652517` | Trả lời cuộc gọi nhóm | [calls.go:285](../calls.go#L285) `zaloCallTransport.GroupCallReply` | [service_call.go:450](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L450) `CallService.GroupCallReply` | [calls_p6c_test.go:291](../calls_p6c_test.go#L291) `TestCallsP6CIncomingGroupRealRTPMediaTransport` | Khớp đường dẫn và mã lệnh 12436. |
| <a id="desktop-126"></a>`652525` | Hủy yêu cầu gọi nhóm | [calls.go:294](../calls.go#L294) `zaloCallTransport.GroupCallCancel` | [service_call.go:454](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L454) `CallService.GroupCallCancel` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12437. |
| <a id="desktop-127"></a>`652533` | Kết thúc cuộc gọi nhóm | [calls.go:297](../calls.go#L297) `zaloCallTransport.GroupCallEnd` | [service_call.go:458](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L458) `CallService.GroupCallEnd` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12438. |
| <a id="desktop-128"></a>`652541` | Báo đổ chuông cuộc gọi nhóm | [calls.go:282](../calls.go#L282) `zaloCallTransport.GroupCallRingRing` | [service_call.go:462](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L462) `CallService.GroupCallRingRing` | [calls_p6c_test.go:291](../calls_p6c_test.go#L291) `TestCallsP6CIncomingGroupRealRTPMediaTransport` | Khớp đường dẫn và mã lệnh 12439. |
| <a id="desktop-129"></a>`652549` | Lấy trạng thái cuộc gọi nhóm | [calls.go:306](../calls.go#L306) `zaloCallTransport.GroupCallInfo` | [service_call.go:478](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L478) `CallService.GroupCallInfo` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12445. |
| <a id="desktop-130"></a>`652557` | Báo hoàn tất phiên gọi nhóm | [calls.go:300](../calls.go#L300) `zaloCallTransport.GroupCallFinish` | [service_call.go:482](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L482) `CallService.GroupCallFinish` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12446. |
| <a id="desktop-131"></a>`652565` | Thông báo cuộc gọi nhóm | [calls.go:309](../calls.go#L309) `zaloCallTransport.GroupCallNotify` | [service_call.go:486](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L486) `CallService.GroupCallNotify` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12447. |
| <a id="desktop-132"></a>`652573` | Duy trì phiên gọi nhóm | [calls.go:312](../calls.go#L312) `zaloCallTransport.GroupCallPing` | [service_call.go:470](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L470) `CallService.GroupCallPing` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12097. |
| <a id="desktop-133"></a>`652581` | Phát tín hiệu đến nhóm đang gọi | [calls.go:303](../calls.go#L303) `zaloCallTransport.GroupCallBroadcast` | [service_call.go:474](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L474) `CallService.GroupCallBroadcast` | [calls_test.go:720](../calls_test.go#L720) `TestCallGroupStateMachine12ParticipantsAndHostPermissions` | Khớp đường dẫn và mã lệnh 12098. |
| <a id="desktop-134"></a>`652589` | Báo trạng thái camera và mic | [calls.go:258](../calls.go#L258) `zaloCallTransport.GetInfo` | [service_call.go:422](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L422) `CallService.GetInfo` | [calls_test.go:618](../calls_test.go#L618) `TestCallHoldUpgradeToVideoAndScreenShare` | Khớp đường dẫn và mã lệnh 12006. |
| <a id="desktop-135"></a>`652597` | Bật hoặc tắt chia sẻ màn hình cá nhân | [screen_share_transition.go:201](../screen_share_transition.go#L201) `callState.runScreenChange`, [calls.go:276](../calls.go#L276) `zaloCallTransport.RequestShareScreen` | [service_call.go:466](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L466) `CallService.RequestShareScreen` | [screen_share_transition_test.go:42](../screen_share_transition_test.go#L42) `TestScreenShareAsyncRechecksSourceBeforeFirstPacket`, [screen_share_transition_test.go:155](../screen_share_transition_test.go#L155) `TestSystemAudioLateReadyCannotReopenStoppedShare` | Khớp đường dẫn và mã lệnh 12064. Cả hai dùng uidTo, callId và status. |
| <a id="contracts-3"></a>`652604` | Phân biệt hai lệnh dùng chung đường dẫn API | [transfer_v1_identity.go:26](../transfer_v1_identity.go#L26) `zaloTransferAPI.ResolveMobileIDs` | [service_mobile_ids.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L53) `ProfileService.ResolveMobileIDs` | [transfer_v1_identity_test.go:21](../transfer_v1_identity_test.go#L21) `TestV1MapOwnersSendersAndArchive` | GET getNoisedUids và POST getnuid ở dòng 653534 cùng dùng /api/znoise. Khi đối chiếu V1 phải chọn POST theo hàm gọi. |
| <a id="desktop-136"></a>`652615` | Tham gia cuộc gọi nhóm | [calls.go:288](../calls.go#L288) `zaloCallTransport.GroupCallJoin` | [service_call.go:426](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L426) `CallService.GroupCallJoin` | [calls_p6c_test.go:291](../calls_p6c_test.go#L291) `TestCallsP6CIncomingGroupRealRTPMediaTransport` | Khớp đường dẫn và mã lệnh 12043. |
| <a id="desktop-137"></a>`652623` | Chia sẻ màn hình trong cuộc gọi nhóm | [screen_share_transition.go:196](../screen_share_transition.go#L196) `callState.runScreenChange`, [calls.go:315](../calls.go#L315) `zaloCallTransport.GroupCallShareScreen` | [service_call.go:430](https://github.com/kami2k1/zalo-api/blob/main/service_call.go#L430) `CallService.GroupCallShareScreen` | [screen_share_transition_test.go:42](../screen_share_transition_test.go#L42) `TestScreenShareAsyncRechecksSourceBeforeFirstPacket`, [screen_share_transition_test.go:155](../screen_share_transition_test.go#L155) `TestSystemAudioLateReadyCannotReopenStoppedShare` | Khớp đường dẫn và mã lệnh 12044. Hai bên gửi cả trạng thái âm thanh và video. |
| <a id="media-63"></a>`652912` | Tìm kiếm sticker | [stickers.go:3303](../stickers.go#L3303) `searchStickersCore` | [service_sticker.go:200](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L200) `StickerService.Search` | [emoji_sticker_test.go:412](../emoji_sticker_test.go#L412) `TestStickerSearchCancellationAndStaleResponseProtection` | Kết quả của từ khóa cũ không được ghi đè danh sách mới. |
| <a id="media-64"></a>`652922` | Danh sách sticker được đề xuất | [stickers.go:3625](../stickers.go#L3625) `fetchStickerCatalogStateFullCore` | [service_sticker.go:218](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L218) `StickerService.ListRecommended` | [emoji_sticker_test.go:717](../emoji_sticker_test.go#L717) `TestStickerCoreSendAndServiceRoutes` | Danh sách đề xuất của kho sticker được lấy riêng với gợi ý khi nhập. |
| <a id="media-65"></a>`652930` | Danh sách bộ sticker cá nhân | [stickers.go:3625](../stickers.go#L3625) `fetchStickerCatalogStateFullCore` | [service_sticker.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L296) `StickerService.ListPersonalized` | [emoji_sticker_test.go:1025](../emoji_sticker_test.go#L1025) `TestFetchStickerCategoriesV2DataURLAndPersonalizedCates` | Đối chiếu thứ tự bộ sticker của tài khoản. |
| <a id="media-66"></a>`652937` | Cập nhật thứ tự bộ sticker | [stickers.go:3936](../stickers.go#L3936) `updatePersonalizedStickersVersionedCore` | [service_sticker.go:328](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L328) `StickerService.UpdatePersonalized` | [media_dock_p6b_test.go:562](../media_dock_p6b_test.go#L562) `TestP6BStickerUpdatePersonalizedWireProtocolAndOrderedSync` | Gửi danh sách bộ sticker kèm phiên bản. |
| <a id="sync-104"></a>`653042` | Ghim hội thoại · lấy danh sách | [login.go:739](../login.go#L739) `runLive`, [conversation_pins.go:91](../conversation_pins.go#L91) `network.loadPinned` | [service_conv.go:162](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L162) `ConvService.ListPinned` | [conversation_pins_test.go:16](../conversation_pins_test.go#L16) `TestConversationPinsServerListReplacesBothTabs` | pinconvers/list nhận định danh thiết bị, tách khỏi danh sách tin ghim trên bảng. |
| <a id="sync-105"></a>`653057` | Ghim hội thoại · trường tab | [actions.go:3262](../actions.go#L3262) `pinConversation`, [sync.go:2876](../sync.go#L2876) `perform` | [service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [conversation_pins_test.go:83](../conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` | Gửi tab của hội thoại khi ghim hoặc bỏ ghim. Ưu tiên là 0, Khác là 1. |
| <a id="sync-107"></a>`653080` | Tin ghim · danh sách nhóm | [shared_board.go:1680](../shared_board.go#L1680) `loadTimelinePins`, [shared_board.go:2615](../shared_board.go#L2615) `fetchPinTopics` | [service_board.go:70](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L70) `BoardService.ListPins` | [board_calendar_test.go:268](../board_calendar_test.go#L268) `TestBoardOnBoardUpdateLiveSync` | board/pin/list nhận groupId, boardVersion và imei. |
| <a id="sync-108"></a>`653094` | Tin ghim · sắp xếp | [chooser.go:224](../chooser.go#L224) `reorderBoardPin` | [service_board.go:89](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L89) `BoardService.UpdatePinOrder` | [board_calendar_test.go:642](../board_calendar_test.go#L642) `TestPinReorderMultiUnpinAndMissingPageJump` | Gửi danh sách topics theo thứ tự mới cùng phiên bản bảng. |
| <a id="sync-109"></a>`653231` | Tin ghim · chọn API nhóm | [actions.go:3529](../actions.go#L3529) `canPinMessage`, [shared_board.go:1267](../shared_board.go#L1267) `pinBoardMessage` | [board_message.go:79](https://github.com/kami2k1/zalo-api/blob/main/board_message.go#L79) `BoardService.PinMessage`, [service_board.go:127](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L127) `BoardService.PinV2`, [service_board.go:108](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L108) `BoardService.Pin` | [pinned_message_parity_test.go:27](../pinned_message_parity_test.go#L27) `TestPinnedMessageBoardTypesAndZeroServerID`, [pinned_message_parity_test.go:107](../pinned_message_parity_test.go#L107) `TestPinnedMessageNonTextUsesPCWireTypes` | Bản gốc có nhánh pinv2 và pin, giữ loại tin và mã gốc. |
| <a id="sync-110"></a>`653251` | Tin ghim · bỏ ghim nhóm | [sync.go:2886](../sync.go#L2886) `perform` | [service_board.go:141](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L141) `BoardService.Unpin`, [service_board.go:159](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L159) `BoardService.UnpinV2` | [pinned_message_parity_test.go:163](../pinned_message_parity_test.go#L163) `TestPinnedMessageLateUnpinCannotTouchAnotherChat`, [pinned_message_parity_test.go:242](../pinned_message_parity_test.go#L242) `TestPinnedMessageMissingTopicNeverFallsBackToLabelOrIndex` | Gửi mã chủ đề, nhánh V2 có phiên bản bảng. |
| <a id="cycle31b-2"></a>`653363` | Hồ sơ · lấy nhóm chung và ảnh công khai | [profile_extra.go:34](../profile_extra.go#L34) `decodePeerExtra`, [social_service.go:822](../social_service.go#L822) `runSocial` | [service_profile.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L296) `ProfileService.GetExtraFor` | [social_test.go:891](../social_test.go#L891) `TestSocialPeerProfileAndMutualGroupsNoIDConfusion`, [profile_extra_test.go:22](../profile_extra_test.go#L22) `TestPeerExtraStrictResponseAndOwner` | Hồ sơ lấy ảnh và groupIds qua GET 11864. Đã kiểm tra ảnh từ hồ sơ, ID dạng số lớn và va chạm mã nhóm với mã người. Không truy vấn lịch sử chat trên luồng vẽ. |
| <a id="media-67"></a>`653424` | Gợi ý sticker chào hỏi | [stickers.go:3330](../stickers.go#L3330) `fetchStickerSuggestionCore` | [service_sticker.go:261](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L261) `StickerService.GetSuggestion` | [emoji_sticker_test.go:717](../emoji_sticker_test.go#L717) `TestStickerCoreSendAndServiceRoutes` | Tách nhánh lời chào khỏi yêu cầu có từ khóa. |
| <a id="sync-13"></a>`653534` | V1 · đổi mã hội thoại di động | [transfer_v1_identity.go:22](../transfer_v1_identity.go#L22) `zaloTransferAPI.ResolveMobileIDs`, [transfer_v1_identity.go:118](../transfer_v1_identity.go#L118) `PhoneTransferManager.v1IdentityMapper` | [service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs` | [transfer_v1_identity_test.go:21](../transfer_v1_identity_test.go#L21) `TestV1MapOwnersSendersAndArchive`, [transfer_v1_identity_test.go:218](../transfer_v1_identity_test.go#L218) `TestV1IdentityLargeIDsAndTypedContactParamsOnly` | Yêu cầu 12390 tách fids và gids. Ánh xạ theo thứ tự, giữ nguyên số lớn. |
| <a id="media-56"></a>`653556` | Gửi ảnh sau bước tải ảnh gốc | [attachment.go:494](../attachment.go#L494) `sendAttachment` | [service_file.go:239](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L239) `FileService.SendPhotoOriginal` | [composer_photo_quality_test.go:130](../composer_photo_quality_test.go#L130) `TestAttachmentHDPreservesPhoto` | Dùng thông tin ảnh đã tải. Chưa kiểm cùng cách ghép album của JS. |
| <a id="sync-65"></a>`653660` | Nhóm · lấy trang cũ hoặc gần nhất | [cloud.go:471](../cloud.go#L471) `fetchCloudHistoryPage`, [offline_reload.go:167](../offline_reload.go#L167) `network.reloadMessages`, [offline_reload.go:368](../offline_reload.go#L368) `network.fillOfflineGroup` | [service_cloud.go:373](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L373) `CloudService.GetRecentV2`, [service_cloud.go:388](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L388) `CloudService.GetOldV2` | [offline_reload_test.go:199](../offline_reload_test.go#L199) `TestOfflineReloadLongHistoryYieldsAndContinuesPastTwentyPages`, [offline_recovery_test.go:85](../offline_recovery_test.go#L85) `TestOfflineReloadLargeQueueDurableProgress` | Bỏ tiền tố nhóm, truyền globalMsgId, số lượng và các mã đã có tại máy. |
| <a id="sync-66"></a>`653686` | Nhảy tới tin theo mã toàn cục | [cloud.go:522](../cloud.go#L522) `fetchCloudRangeV2`, [shared_board.go:2495](../shared_board.go#L2495) `jumpBoardMessage` | [service_cloud.go:402](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L402) `CloudService.RangeGetV2` | [qa_pins_test.go:13](../qa_pins_test.go#L13) `TestQAPinJumpMatchesGlobalMessageIDAndKeepsBoardState`, [qa_pins_test.go:54](../qa_pins_test.go#L54) `TestQAFetchPinnedGlobalMessageIDFromCloud`, [qa_pins_test.go:67](../qa_pins_test.go#L67) `TestQAPinJumpDropsStaleAsyncResultAfterChatSwitch` | Dùng msgJump và globalMsgId, phân biệt với tải trang mới nhất. |
| <a id="sync-8"></a>`653719` | V1 · truy vấn gói theo phiên | [transfer_receive.go:327](../transfer_receive.go#L327) `PhoneTransferManager.waitForCrossDB`, [transfer_v1_import.go:91](../transfer_v1_import.go#L91) `parsePhoneV1Chunks` | [service_cloud.go:572](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L572) `CloudService.GetCrossDB` | [transfer_v1_http_test.go:10](../transfer_v1_http_test.go#L10) `TestV1CrossDBRequiresOriginalBinding`, [phone_transfer_test.go:873](../phone_transfer_test.go#L873) `TestPhoneTransferV1UsesLatePushedChunkAfterCrossDBTransientError` | Giữ db_info qua đường HTTP, không dùng khóa tự điền để xác thực gói. |
| <a id="sync-9"></a>`653725` | V1 · yêu cầu điện thoại | [phone_transfer.go:4427](../phone_transfer.go#L4427) `PhoneTransferManager.requestTransferChunks` | [service_cloud.go:507](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L507) `CloudService.PullMobileMsg` | [phone_transfer_test.go:796](../phone_transfer_test.go#L796) `TestPhoneTransferV1PullMobileAndCrossDBHappyPath` | Từ mốc dương thì tăng một đơn vị, lần đầu dùng 0. |
| <a id="sync-10"></a>`653745` | V1 · hủy yêu cầu | [phone_transfer.go:3784](../phone_transfer.go#L3784) `PhoneTransferManager.Cancel`, [phone_transfer.go:5742](../phone_transfer.go#L5742) `PhoneTransferManager.abortWithError` | [service_cloud.go:521](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L521) `CloudService.CancelPullMobileMsg` | [phone_transfer_test.go:1112](../phone_transfer_test.go#L1112) `TestPhoneTransferMidTransferCancelAndCleanup` | Có yêu cầu hủy riêng với thiết bị và khóa của phiên. |
| <a id="sync-11"></a>`653756` | V2 · phương thức yêu cầu HTTP | [phone_transfer.go:4982](../phone_transfer.go#L4982) `PhoneTransferManager.requestSyncV2Session` | [service_cloud.go:654](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L654) `CloudService.RequestTransferSyncV2` | [transfer_query_test.go:10](../transfer_query_test.go#L10) `TestSyncV2RemotePreparationPlan` | JS có đường HTTP 12888. Luồng chạy của Go dùng WS 590, cần phân biệt hai kênh. |
| <a id="sync-12"></a>`653767` | V1 · dọn bản chụp trên điện thoại | [phone_transfer.go:5576](../phone_transfer.go#L5576) `PhoneTransferManager.sendCompletionACK` | [service_cloud.go:535](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L535) `CloudService.DeleteMobileSnapshot` | [transfer_v1_import_test.go:79](../transfer_v1_import_test.go#L79) `TestV1ManagerDatabaseFlow` | cleanSync dùng public_key và imei. Chỉ cho phép sau khi ghi xong. |
| <a id="continuity-26"></a>`653834` | Rời nhóm · không dựng lại bản xem trước đã xóa | [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture`, [internal/inbox/member_state.go:68](../internal/inbox/member_state.go#L68) `DeletionBoundary.Covers`, [archive_delete.go:119](../archive_delete.go#L119) `archive.ClearHistoryThrough` | — | [conversation_delete_replay_test.go:125](../conversation_delete_replay_test.go#L125) `TestLeaveGroupPanelConfirmedSkewedPreviewSDL` | Thử từ nút ở bảng thông tin nhóm, xác nhận và mở lại với thời gian trên bản xem trước lệch một phút. Giao dịch dùng dịch vụ giả. |
| <a id="sync-95"></a>`653834` | Xóa hội thoại cá nhân | [conversation_delete.go:20](../conversation_delete.go#L20) `deleteConversationRemote`, [archive_delete.go:119](../archive_delete.go#L119) `archive.ClearHistoryThrough` | [service_message.go:987](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L987) `MessageService.DeleteConversationAt` | [conversation_delete_test.go:15](../conversation_delete_test.go#L15) `TestDeleteConversationThroughConfirmationAndTransport`, [archive_delete_test.go:10](../archive_delete_test.go#L10) `TestDeleteHistorySurvivesRestartAndDelayedPages` | message/deleteconver nhận toid, cliMsgId, conver, onlyMe và imei. |
| <a id="sync-96"></a>`653862` | Xóa hội thoại nhóm | [conversation_delete.go:20](../conversation_delete.go#L20) `deleteConversationRemote`, [archive_delete.go:119](../archive_delete.go#L119) `archive.ClearHistoryThrough` | [service_group.go:785](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L785) `GroupService.DeleteConversationAt` | [conversation_delete_test.go:15](../conversation_delete_test.go#L15) `TestDeleteConversationThroughConfirmationAndTransport`, [delete_for_me_regression_test.go:204](../delete_for_me_regression_test.go#L204) `TestDeleteConversationSidebarKeepsNewSelfEcho` | group/deleteconver dùng grid và mốc conver, khác thao tác rời nhóm. |
| <a id="sync-64"></a>`654267` | Lấy tin cuối theo hội thoại | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors`, [profiles.go:344](../profiles.go#L344) `preloadWithArchive` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [offline_recovery_test.go:13](../offline_recovery_test.go#L13) `TestOfflineReloadCloseDuringPreviewRecoversGap`, [offline_reload_test.go:254](../offline_reload_test.go#L254) `TestOfflineRestartRecoversUnopenedGroupsAndResumes` | Gửi threadIdLocalMsgId cùng định danh thiết bị để lấy bản xem trước. |
| <a id="controls-5"></a>`654268` | Tải trước · tham số threadIdLocalMsgId | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors`, [archive_directory.go:274](../archive_directory.go#L274) `archive.mergeUnreadCheckpoints` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [cursor_restart_guard_test.go:128](../cursor_restart_guard_test.go#L128) `TestRestartCursorBoundedLookbehindPreservesUnread` | Khi không xác nhận được mã trước 16 hàng tạm, dùng bằng chứng riêng của tin đến nếu có. Giữ số chưa đọc và bỏ mốc chưa chứng minh được. |
| <a id="sync-67"></a>`654277` | Đối soát mốc đọc từ máy chủ | [unread.go:442](../unread.go#L442) `decodeUnreadLastSeen`, [unread.go:500](../unread.go#L500) `fetchUnreadLastSeen`, [unread.go:581](../unread.go#L581) `unreadState.applyLastSeen`, [unread.go:808](../unread.go#L808) `network.reconcileStoredUnread` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [unread_test.go:422](../unread_test.go#L422) `TestUnreadGetLastSeenHydration`, [read_view_test.go:214](../read_view_test.go#L214) `TestReconcilePrioritizesAllUnreadAndKeepsSuccessfulBatches`, [offline_reload_test.go:104](../offline_reload_test.go#L104) `TestOfflineReloadDoesNotMarkUnopenedMessagesSeen` | get-last-seen tách group và oneone, đây là truy vấn mốc đọc. |
| <a id="desktop-138"></a>`654337` | Đọc lịch sử tìm kiếm theo phiên bản | [all_search_sync.go:38](../all_search_sync.go#L38) `recentSearchStore.syncSession` | [service_cloud.go:1142](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L1142) `SettingService.ListRecentSearchAt` | [all_search_pc_test.go:78](../all_search_pc_test.go#L78) `TestSearchPCRecentSearchSyncFlagsAndBatch`, [history_search_test.go:581](../history_search_test.go#L581) `TestAllSearchRecentSearchSync` | Khớp GET và mã 12125. |
| <a id="desktop-139"></a>`654345` | Gửi cập nhật lịch sử tìm kiếm | [all_search.go:571](../all_search.go#L571) `buildRecentSearchPayload`, [all_search.go:649](../all_search.go#L649) `updateRecentSearchWith`, [all_search_sync.go:157](../all_search_sync.go#L157) `recentSearchSession.flush` | [service_cloud.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L1162) `SettingService.UpdateRecentSearch` | [all_search_pc_test.go:78](../all_search_pc_test.go#L78) `TestSearchPCRecentSearchSyncFlagsAndBatch`, [history_search_test.go:581](../history_search_test.go#L581) `TestAllSearchRecentSearchSync` | Khớp POST và mã 12126. Tách danh sách liên hệ và từ khóa. |
| <a id="desktop-140"></a>`654637` | Báo chuyển ứng dụng về nền | [desktop.go:1277](../desktop.go#L1277) `desktopManager.hideToTray`, [desktop.go:1304](../desktop.go#L1304) `notifyBackgroundState` | [service_profile.go:702](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L702) `ProfileService.ChangeFgToBg` | [desktop_test.go:399](../desktop_test.go#L399) `TestTrayLifecycleCloseAndQuit` | Cả hai dùng POST, Go kiểm tra phản hồi theo mã 12135. |
| <a id="receipts-10"></a>`658110` | Nhóm · đọc đúng thành viên của từng loại xác nhận | [outbound_activity.go:861](../outbound_activity.go#L861) `network.recordThreadStatusWatermark` | [client_events.go:554](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L554) `DecodeMessageReceipt` | [receipt_peer_test.go:8](https://github.com/kami2k1/zalo-api/blob/main/receipt_peer_test.go#L8) `TestGroupReadDoesNotNameDeliveryOnlyPeers` | Chỉ ghi nhận các thành viên được chỉ đích danh trong dữ liệu tương ứng. |
| <a id="cycle31b-51"></a>`687129` | Gợi ý · thao tác theo lời chào và quan hệ bạn bè | [contact_center.go:4558](../contact_center.go#L4558) `contactCenterPanel.inlineAcceptFriend`, [contact_center.go:4585](../contact_center.go#L4585) `contactCenterPanel.openFriendCenterChat` | [service_friend.go:190](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L190) `FriendService.Accept` | [contact_center_related_test.go:383](../contact_center_related_test.go#L383) `TestFriendCenterSuggestionGreetingActionsSDL`, [contact_center_related_test.go:450](../contact_center_related_test.go#L450) `TestFriendCenterKnownFriendCanChatWithoutAddingSDL` | Hiện nút phản hồi thay cho thêm bạn nếu gợi ý kèm lời mời. Khi đã là bạn chỉ mở trò chuyện, không gửi tự động. Kiểm bằng máy chủ giả. |
| <a id="cycle31b-11"></a>`687210` | Gợi ý kết bạn · bấm số nhóm chung | [contact_center.go:3243](../contact_center.go#L3243) `contactCenterPanel.openFriendCenterGroups`, [contact_center.go:3270](../contact_center.go#L3270) `contactCenterPanel.visibleSuggestions`, [contact_center.go:1926](../contact_center.go#L1926) `openRelatedGroup` | [service_friend.go:293](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L293) `FriendService.GetRelatedGroups` | [contact_center_related_test.go:147](../contact_center_related_test.go#L147) `TestFriendCenterCardLinksUseBatchSDL`, [contact_center_related_test.go:125](../contact_center_related_test.go#L125) `TestFriendCenterInlineCountCannotOverrideDisabledFlag` | Cờ fr_list chỉ chi phối dòng nhóm chung của thẻ gợi ý. SDL kiểm ba độ rộng, không tải lại khi bấm và không chọn nhầm hội thoại cá nhân có cùng số. |
| <a id="cycle31b-52"></a>`687417` | Lời mời · chỉ chuyển chat ở đúng màn hình | [contact_center.go:4585](../contact_center.go#L4585) `contactCenterPanel.openFriendCenterChat`, [contact_center.go:4573](../contact_center.go#L4573) `friendCenterChatSlot` | [service_friend.go:190](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L190) `FriendService.Accept` | [contact_center_related_test.go:490](../contact_center_related_test.go#L490) `TestFriendCenterAcceptSelectsConversationOnlyForActiveRequests` | Sau phản hồi thành công, kiểm lại tài khoản và màn hình hiện tại trước khi chọn cuộc trò chuyện. Không thay lựa chọn của người dùng khi đã sang thẻ khác. |
| <a id="cycle31b-43"></a>`699872` | Thẻ Zinstant · mở đúng bảng theo hành động | [message_cards_rich.go:3517](../message_cards_rich.go#L3517) `zinstantClick` | — | [zinstant_pc_actions_test.go:86](../zinstant_pc_actions_test.go#L86) `TestZinstantPCGroupActionScope`, [zinstant_pc_actions_test.go:40](../zinstant_pc_actions_test.go#L40) `TestZinstantPCActionsByClickOnly` | Tách ảnh, thông tin hội thoại, thành viên và cài đặt nhóm. Kiểm tra quyền ở đúng hội thoại trước khi xử lý thao tác. |
| <a id="cycle31b-47"></a>`724577` | Tải tin cuối · gom thay đổi khi nhận nhiều nhóm | [profiles.go:400](../profiles.go#L400) `applyPreviewsSnapshot`, [internal/inbox/inbox.go:1855](../internal/inbox/inbox.go#L1855) `PageReplay.Preview`, [internal/inbox/inbox.go:1884](../internal/inbox/inbox.go#L1884) `PageReplay.Publish` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [preview_batch_test.go:15](../preview_batch_test.go#L15) `TestPreloadCoalescesGroupHeadsButRetainsAllUnread`, [internal/inbox/replay_bench_test.go:40](../internal/inbox/replay_bench_test.go#L40) `TestReloadCoalescesBurstButNeverDelaysLiveArrival` | Giữ nguyên mốc tin đã lưu, số chưa đọc và tín hiệu tin trực tiếp. Với nhiều dòng trong cùng phản hồi tải trước, Go giới hạn lần đánh thức giao diện ở từng đợt và cập nhật nốt khi kết thúc. |
| <a id="cycle31b-23"></a>`726040` | Ghim · đọc lại nội dung ghim khi lịch sử đổi | [popout_pins.go:145](../popout_pins.go#L145) `popoutChatWindow.pollPins`, [transfer_completion.go:49](../transfer_completion.go#L49) `network.refreshPhoneHistory` | [service_board.go:70](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L70) `BoardService.ListPins`, [service_board.go:588](https://github.com/kami2k1/zalo-api/blob/main/service_board.go#L588) `BoardService.ListFriendBoard` | [popout_pins_test.go:413](../popout_pins_test.go#L413) `TestPopoutPinsRefreshAfterTransfer`, [popout_pins_live_test.go:46](../popout_pins_live_test.go#L46) `TestLivePopoutPinsReadOnly` | So sánh danh sách máy chủ với thanh ghim ở cửa sổ SDL trống và có dữ liệu. Thử nghiệm tài khoản cần bật riêng, chỉ cho phép đọc thông tin và danh sách ghim. |
| <a id="cycle31b-18"></a>`727031` | Tin chưa đọc · nối lại lần lấy mốc đọc | [unread_retry.go:106](../unread_retry.go#L106) `network.lookupUnreadCursors`, [unread_retry.go:169](../unread_retry.go#L169) `network.tickUnreadRetry` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [unread_retry_test.go:19](../unread_retry_test.go#L19) `TestUnreadRetryPrivateSessionUsesGetLastSeen`, [unread_retry_test.go:39](../unread_retry_test.go#L39) `TestUnreadRetryReconnectDefersDuplicateLookups` | Đọc lại mốc từ máy chủ sau kết nối lại, kể cả khi không lưu lịch sử. Không gửi tín hiệu đã xem trong thao tác này. |
| <a id="cycle31b-19"></a>`727115` | Tin chưa đọc · tiếp tục phần còn thiếu của lô | [unread_retry.go:77](../unread_retry.go#L77) `network.unreadRetryIDs`, [unread_retry.go:106](../unread_retry.go#L106) `network.lookupUnreadCursors`, [unread.go:581](../unread.go#L581) `unreadState.applyLastSeen` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [unread_retry_test.go:133](../unread_retry_test.go#L133) `TestUnreadRetryResumesOnlyUnfinishedGroupsAndUsers`, [unread_retry_test.go:381](../unread_retry_test.go#L381) `TestUnreadRetryDoesNotAdvanceHeadsOutsideRetryBatch` | Tối đa 50 nhóm và 50 cuộc trò chuyện riêng mỗi lượt. Chỉ đưa các phần chưa xác nhận vào đợt thử lại. |
| <a id="cycle31b-20"></a>`727223` | Tin chưa đọc · thử lại sau lỗi kết nối | [unread_retry.go:63](../unread_retry.go#L63) `network.unreadRetryDeadline`, [unread_retry.go:169](../unread_retry.go#L169) `network.tickUnreadRetry` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [unread_retry_test.go:107](../unread_retry_test.go#L107) `TestUnreadRetryBackoffMatchesLastSeenManager`, [unread_retry_test.go:303](../unread_retry_test.go#L303) `TestUnreadRetryEmptySuccessDoesNotClearOrRetry` | Gom yêu cầu trùng và phân biệt dữ liệu rỗng hợp lệ với lỗi kết nối. Mốc chưa xác nhận không xóa số chưa đọc. |
| <a id="media-86"></a>`727436` | Lấy lại URL tải cloud theo thời hạn | — | — | — | JS lưu URL theo khóa riêng và thời gian hiệu lực. Chưa thấy đối chiếu đầy đủ ở Go. |
| <a id="media-73"></a>`731656` | Tên cờ tương thích JPEG XL | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | Go bỏ cờ jxlstatus khi chuyển nguồn sang JPEG. |
| <a id="media-85"></a>`733399` | Tìm mục zCloud để khôi phục nguồn tải | [photo_session.go:55](../photo_session.go#L55) `downloadMediaFile` | — | — | Chưa tìm thấy truy vấn CloudService.getCloudItem trong đường tải của Go. |
| <a id="cycle31b-9"></a>`736028` | Gợi ý kết bạn · hợp nhất người trùng | [contact_center.go:551](../contact_center.go#L551) `decodeRecommendations` | — | [contact_center_related_test.go:19](../contact_center_related_test.go#L19) `TestFriendCenterDeduplicatesRequestsAndSuggestions` | Chọn duy nhất một thẻ cho mỗi người theo loại đề xuất và nội dung lời mời. |
| <a id="cycle31b-49"></a>`736088` | Gợi ý · sắp theo nguồn và tên | [contact_center.go:539](../contact_center.go#L539) `sortFriendCenterRuns`, [contact_center.go:551](../contact_center.go#L551) `decodeRecommendations` | [service_friend.go:311](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L311) `FriendService.ListRecommendsV2` | [contact_center_related_test.go:311](../contact_center_related_test.go#L311) `TestFriendCenterSortSuggestionsBySourceThenVietnameseName` | Đối chiếu thứ tự nguồn và tên, dùng phép so sánh tiếng Việt. Thử cả tên tiếng Việt có dấu và nguồn không xác định. |
| <a id="cycle31b-10"></a>`736186` | Gợi ý kết bạn · tải nhóm chung theo lô | [contact_center.go:3185](../contact_center.go#L3185) `contactCenterPanel.loadFriendCenterGroups`, [contact_center.go:3156](../contact_center.go#L3156) `decodeFriendCenterGroups`, [profile_extra.go:252](../profile_extra.go#L252) `network.refreshPeerGroups` | [service_friend.go:293](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L293) `FriendService.GetRelatedGroups` | [contact_center_related_test.go:89](../contact_center_related_test.go#L89) `TestFriendCenterListReadyBeforeRelatedGroups`, [contact_center_related_test.go:247](../contact_center_related_test.go#L247) `TestFriendCenterLateResponseDoesNotCrossSessions`, [profile_extra_test.go:113](../profile_extra_test.go#L113) `TestPeerExtraMembershipAndBatchedUpdates` | POST 11439 gom người trong lời mời đến và gợi ý. Chỉ cập nhật người có khóa trả về, không thay ảnh hay kéo dài hạn lưu hồ sơ. |
| <a id="media-71"></a>`738453` | Nguồn ảnh và ảnh nhỏ thay thế | [internal/inbox/card.go:603](../internal/inbox/card.go#L603) `photoSources`, [internal/inbox/card.go:593](../internal/inbox/card.go#L593) `inlinePhotoThumb` | — | [photo_placeholder_test.go:18](../photo_placeholder_test.go#L18) `TestPhotoInlineEnvelopeAndAlbum` | Theo dõi các biến thể ảnh cùng dữ liệu thu nhỏ nhúng trong tin. |
| <a id="cycle31b-50"></a>`739898` | Lời mời · nhãn nguồn | [contact_center.go:2756](../contact_center.go#L2756) `friendSourceLabel` | [service_friend.go:311](https://github.com/kami2k1/zalo-api/blob/main/service_friend.go#L311) `FriendService.ListRecommendsV2` | [contact_center_related_test.go:370](../contact_center_related_test.go#L370) `TestFriendCenterSourceLabels` | Phân biệt nhóm, danh thiếp, số điện thoại, tên người dùng và gợi ý theo mã nguồn của PC. |
| <a id="cycle31b-3"></a>`740203` | Hồ sơ · dùng lại dữ liệu trong 5 phút | [profile_extra.go:169](../profile_extra.go#L169) `peerExtraCache.get`, [friend_start.go:79](../friend_start.go#L79) `network.friendCardExtra`, [profiles.go:1954](../profiles.go#L1954) `requestStrangerMutualGroups` | [service_profile.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L296) `ProfileService.GetExtraFor` | [profile_extra_test.go:39](../profile_extra_test.go#L39) `TestPeerExtraJoinsRequestsAndKeepsPrivateCopies` | Từ chối bản thân, người không hợp lệ và My Documents. Header, thẻ bạn bè, hồ sơ và bảng phải dùng chung kết quả theo người và phiên. Đã kiểm tra yêu cầu đồng thời, hết hạn và sao chép độc lập. |
| <a id="media-145"></a>`767253` | Hiện dải khi chỉ có GIF | [sticker_suggestion.go:278](../sticker_suggestion.go#L278) `stickerSuggestionPoll` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:126](../sticker_suggestion_gif_test.go#L126) `TestStickerSuggestionGIFOnlyAndThreadGuard` | Danh sách sticker rỗng vẫn có thể hiện gợi ý GIF hợp lệ. |
| <a id="media-146"></a>`767310` | Tách dữ liệu sticker và GIF khi nhận | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch`, [sticker_suggestion.go:76](../sticker_suggestion.go#L76) `parseSuggestionGIFs` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire`, [sticker_suggestion_gif_test.go:174](../sticker_suggestion_gif_test.go#L174) `TestStickerSuggestionGIFRejectsInvalidSources` | Đọc sugg_sticker và sugg_gif độc lập. Không biến một ID trống thông tin thành GIF có thể gửi. |
| <a id="media-147"></a>`767364` | Hạn số lượng áp dụng cho sticker | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch`, [sticker_suggestion.go:278](../sticker_suggestion.go#L278) `stickerSuggestionPoll` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_gif_test.go:68](../sticker_suggestion_gif_test.go#L68) `TestStickerSuggestionGIFSelectionAndWire` | Chỉ cắt danh sách sticker theo sticker_display khi đã bật gợi ý. Không cắt chung GIF. |
| <a id="sync-63"></a>`794806` | Khởi động · tách tin và mốc đọc | [profiles.go:400](../profiles.go#L400) `applyPreviewsSnapshot`, [unread.go:349](../unread.go#L349) `unreadState.applyClearUnread` | [service_conv.go:31](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L31) `ConvService.GetLastMsgs` | [startup_gap_test.go:13](../startup_gap_test.go#L13) `TestStartupScopedClearUnreadPreservesMainConversation`, [startup_gap_test.go:52](../startup_gap_test.go#L52) `TestStartupOrdinaryClearUnreadStillApplies` | Phản hồi preload có cả allmsgs và clearUnreads, cần xử lý hai luồng riêng. |
| <a id="media-99"></a>`882214` | Ẩn sticker đã gỡ hoặc có trạng thái khóa | [stickers.go:4691](../stickers.go#L4691) `stickerPanel.isHiddenSticker`, [stickers.go:3481](../stickers.go#L3481) `parseRemovedStickers` | [service_sticker.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L296) `StickerService.ListPersonalized` | [r2_visual_sticker_test.go:402](../r2_visual_sticker_test.go#L402) `TestR2StickerRemoveObjectArray21OwnedPacksAndPackBar` | Kiểm tình trạng của mục và danh sách đã gỡ. |
| <a id="media-87"></a>`904943` | Vô hiệu hóa trạng thái của tệp cục bộ | [photo_saved.go:116](../photo_saved.go#L116) `savedPhotoCache.load`, [photo_saved.go:45](../photo_saved.go#L45) `savedPhotoFile.matches` | — | [photo_saved_test.go:110](../photo_saved_test.go#L110) `TestSavedPhotoCacheRejectsChangedFile`, [photo_saved_index_test.go:146](../photo_saved_index_test.go#L146) `TestSavedPhotoIndexRejectsRestoredFileChanges` | Go kiểm tệp bị thay đổi cả trong phiên và khi khôi phục chỉ mục. |
| <a id="cycle31b-7"></a>`918903` | Hồ sơ · danh sách ảnh và ẩn nhóm riêng tư | [social.go:276](../social.go#L276) `openPeerProfile`, [social.go:888](../social.go#L888) `visibleMutualItems`, [social_ui.go:494](../social_ui.go#L494) `socialDialog.computeProfileLayout` | [service_profile.go:296](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L296) `ProfileService.GetExtraFor` | [profile_extra_test.go:22](../profile_extra_test.go#L22) `TestPeerExtraStrictResponseAndOwner`, [social_test.go:891](../social_test.go#L891) `TestSocialPeerProfileAndMutualGroupsNoIDConfusion` | Không dùng nhầm ảnh hoặc nội dung tin trong hội thoại cho phần ảnh cá nhân. Chỉ đưa tối đa bốn ảnh từ nguồn hợp lệ vào lưới hiện tại. Chưa xử lý mọi biến thể photoMetas. |
| <a id="controls-6"></a>`935810` | Chưa đọc · loại ID cục bộ khi ghi nhận đã mở | [internal/inbox/marks.go:8](../internal/inbox/marks.go#L8) `Store.rememberPreviewRead`, [internal/inbox/marks.go:52](../internal/inbox/marks.go#L52) `Store.ConfirmMark`, [internal/inbox/inbox.go:2195](../internal/inbox/inbox.go#L2195) `Store.readLocked` | — | [internal/inbox/provisional_read_test.go:9](../internal/inbox/provisional_read_test.go#L9) `TestReadBehindProvisionalPreviewKeepsLaterMessagesUnread`, [internal/inbox/provisional_read_test.go:52](../internal/inbox/provisional_read_test.go#L52) `TestProvisionalPreviewClearUsesOnlyConfirmedReceipts` | Điều kiện về nguồn tin cho biết khi nào có thể tin mã máy chủ. Không suy ra đã đọc tin đến sau từ mã tạm lớn hơn nó. |
| <a id="continuity-25"></a>`948144` | Xóa cuộc trò chuyện · cùng mã tin nhưng lệch đồng hồ | [internal/inbox/member_state.go:68](../internal/inbox/member_state.go#L68) `DeletionBoundary.Covers`, [archive_delete.go:119](../archive_delete.go#L119) `archive.ClearHistoryThrough` | — | [conversation_delete_replay_test.go:17](../conversation_delete_replay_test.go#L17) `TestConversationDeleteOriginalIDSurvivesRestartAndF5` | Mốc xóa nhận diện được đúng tin cuối đã xác nhận ngay cả khi bản lưu khác thời gian. Giữ tin mới có mã khác tới sau lúc xác nhận. |

## `study/pc-26.12.20/libs/perf-tracing/runtime.js`

**Đã đọc hết JS** · Tạo mốc theo cấp và lưu thời điểm khởi động, hiển thị cửa sổ, chọn cuộc trò chuyện. Ghi ra console mặc định tắt.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-5"></a>`37` | Đo mốc khởi động | — | — | — | Bản gốc lưu các cặp mốc và thời điểm trong bộ nhớ. Chưa tìm thấy bộ đếm cùng các mốc này ở Go. |

## `study/pc-26.12.20/main-dist/0.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-6"></a>`@1142` | Thống kê lỗi đọc dữ liệu chuyển đổi | — | — | — | Phần vừa đọc ghi số liệu khi đọc lỗi và đọc lại thành công. Chưa ghép với luồng gửi thống kê tương ứng ở Go. |

## `study/pc-26.12.20/main-dist/10.js`

**Đã đọc hết JS** · Nguồn định danh máy trên macOS, kiểm tra định dạng kết quả và xử lý lỗi.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-10"></a>`@119` | Nhận diện máy trên macOS | — | — | — | Đoạn nhận diện máy phục vụ môi trường hệ điều hành. Chưa có đối chiếu tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/11.js`

**Đã đọc hết JS** · Nhánh Windows phân biệt kiến trúc tiến trình, kiểm tra kết quả và xử lý lỗi lấy định danh.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-11"></a>`@119` | Nhận diện máy trên Windows | — | — | — | Đoạn nhận diện máy phục vụ môi trường hệ điều hành. Chưa có đối chiếu tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/12.js`

**Đã đọc hết JS** · Nhánh Linux thử hai vị trí cấu hình, dừng ở kết quả hợp lệ đầu tiên.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-12"></a>`@121` | Nhận diện máy trên Linux | — | — | — | Đoạn nhận diện máy phục vụ môi trường hệ điều hành. Chưa có đối chiếu tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/13.js`

**Đã đọc hết JS** · Nhánh nền tảng chưa hỗ trợ chỉ ghi thông tin chẩn đoán.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-13"></a>`@119` | Nhận diện máy trên nền tảng khác | — | — | — | Đoạn nhận diện máy phục vụ môi trường hệ điều hành. Chưa có đối chiếu tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/14.js`

**Đã đọc hết JS** · Chỉ xuất lại hàm lấy danh sách ổ đĩa của module khác.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-8"></a>`@98` | Thông tin ổ đĩa | [storage_volume_windows.go:7](../storage_volume_windows.go#L7) `archiveVolumeSpace`, [storage_volume_linux.go:7](../storage_volume_linux.go#L7) `archiveVolumeSpace` | — | [settings_nav_parity_test.go:13](../settings_nav_parity_test.go#L13) `TestSettingsStorageIconReadsFreeVolumeSpace` | Đây là điểm xuất getDrivesInfo. Go lấy dung lượng của ổ chứa kho ứng dụng, chưa xác minh mọi thông tin ổ. |

## `study/pc-26.12.20/main-dist/15.js`

**Đã đọc hết JS** · RestructureMediaQos ghi chỉ số di chuyển đường dẫn media, NTFS, hard link và quét lại. V1 và V2 trong tệp này chỉ tổ chức tệp media, độc lập với đồng bộ tin nhắn điện thoại.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="cycle31b-27"></a>`@0` | Chuyển cấu trúc thư mục · kiểm tra và khôi phục nguồn | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData`, [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir`, [single_instance_profile.go:33](../single_instance_profile.go#L33) `profileInstanceSuffixes` | — | [profile_move_isolation_test.go:181](../profile_move_isolation_test.go#L181) `TestProfileMovePendingCollisionOnlyLocksSource`, [profile_move_isolation_test.go:274](../profile_move_isolation_test.go#L274) `TestProfileMoveRegistryFailureLeavesEmptyTargetForRetry` | Module này là phần ghi chỉ số chuyển cấu trúc media của PC. Go có luồng di chuyển riêng cho toàn hồ sơ, kiểm tra đích trước khi khóa, không ghi đè nguồn cũ. Hai phiên bản bố trí tệp khác với đồng bộ qua điện thoại. |
| <a id="runtime-7"></a>`@2319` | Thống kê dữ liệu sau di chuyển | [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | Có báo cáo sai lệch khi di chuyển. File Go là đường di chuyển dữ liệu tương ứng, chưa đối chiếu được bộ thống kê. |

## `study/pc-26.12.20/main-dist/9.js`

**Đã đọc hết JS** · Nguồn định danh máy theo BSD, có đường dự phòng khi cách đọc đầu tiên lỗi. Không thực thi thao tác này.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-9"></a>`@118` | Nhận diện máy trên BSD | — | — | — | Đoạn nhận diện máy phục vụ môi trường hệ điều hành. Chưa có đối chiếu tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/compact-app-preload.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-2"></a>`@1310932` | Sao lưu · chọn thư mục xuất | [local_data.go:472](../local_data.go#L472) `archive.exportChat`, [folder_picker_windows.go:68](../folder_picker_windows.go#L68) `chooseFolder`, [picker_linux.go:110](../picker_linux.go#L110) `chooseFolder` | — | [local_data_test.go:191](../local_data_test.go#L191) `TestLocalDataExportJSONLAndCancellation` | PC mở hộp chọn thư mục và nhớ lựa chọn trong phiên xuất. Go có hộp chọn thư mục riêng, còn xuất từng chat mặc định lưu vào Downloads/ZaloGo/Exports. |
| <a id="native-3"></a>`@1312716` | Khôi phục · chọn bản sao lưu ZIP | [local_data.go:403](../local_data.go#L403) `exportLocalChat` | — | [local_data_test.go:191](../local_data_test.go#L191) `TestLocalDataExportJSONLAndCancellation` | PC lọc tệp ZIP khi nhập bản sao lưu. Go có luồng xuất từng hội thoại ra JSONL. Chưa thấy luồng nhập ZIP tương ứng. |

## `study/pc-26.12.20/main-dist/compact-app.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-4"></a>`@1153269` | Cửa sổ ứng dụng compact | — | — | — | Bộ nạp giữ một cửa sổ và từ chối tạo lần thứ hai. Chưa thấy cửa sổ chạy ứng dụng compact độc lập trong Go. |
| <a id="native-5"></a>`@4416380` | Chụp màn hình · đăng ký lại phím tắt | [screenshot_hotkeys_windows.go:137](../screenshot_hotkeys_windows.go#L137) `winScreenshotKeys.replace`, [screenshot_hotkeys.go:93](../screenshot_hotkeys.go#L93) `setScreenshotKey` | — | [screenshot_hotkeys_windows_test.go:12](../screenshot_hotkeys_windows_test.go#L12) `TestWinScreenshotKeysReplaceOnlyAfterSuccess`, [screenshot_hotkeys_windows_test.go:72](../screenshot_hotkeys_windows_test.go#L72) `TestWinScreenshotSettingsWaitForRegistration` | PC chỉ gỡ tổ hợp cũ sau khi đăng ký mới thành công. Go trên Windows dùng ID dự phòng, giữ phím cũ và cài đặt cũ nếu tổ hợp mới bị chiếm. |

## `study/pc-26.12.20/main-dist/main.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-16"></a>`@483632` | Cửa sổ chat · kích thước và điểm mở lần đầu | [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [window_caption_cycle_test.go:11](../window_caption_cycle_test.go#L11) `TestPopoutFirstWindowSizeAndCascadeReset` | Đối chiếu kích thước 470 × 570 và cách tính vị trí tương đối theo cửa sổ chính tại @484152 và @485807. |
| <a id="native-6"></a>`@486602` | Cửa sổ con · tạo và khôi phục vị trí | [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds`, [popout_chat.go:526](../popout_chat.go#L526) `openPopoutChat`, [photo_viewer.go:594](../photo_viewer.go#L594) `openPhotoEntryFrom` | — | [multiwin_test.go:309](../multiwin_test.go#L309) `TestMultiWinPopoutCapCascadeDedupAndEntrypoints` | PC liên kết cửa sổ với tên khung, khôi phục kích thước và lưu riêng cửa sổ xem ảnh theo ID. Go tính vị trí cửa sổ chat và tra theo hội thoại. |
| <a id="continuity-18"></a>`@488371` | Cửa sổ ảnh · thu nhỏ, phóng to và khôi phục | [multiwin.go:595](../multiwin.go#L595) `sdlSubWindow.applyLogicalSize`, [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent`, [multiwin.go:1608](../multiwin.go#L1608) `recordPTVBoundsFromSub` | — | [window_caption_cycle_test.go:152](../window_caption_cycle_test.go#L152) `TestPhotoCaptionResizeAndDelayedInputSDL` | Giữ kích thước thường trước khi phóng to và bỏ thao tác đến trễ khi cửa sổ ảnh đã thu nhỏ. Kiểm thử bằng cửa sổ SDL ẩn. |
| <a id="continuity-17"></a>`@490268` | Cửa sổ chat · đặt lại vị trí sau khi đóng | [popout_chat.go:233](../popout_chat.go#L233) `closePopoutChatBySub`, [popout_chat.go:404](../popout_chat.go#L404) `computePopoutChatBounds` | — | [window_caption_cycle_test.go:11](../window_caption_cycle_test.go#L11) `TestPopoutFirstWindowSizeAndCascadeReset` | Khi đóng cửa sổ con, PC cập nhật danh sách và điểm đặt cửa sổ tiếp theo. |
| <a id="native-7"></a>`@491189` | Cửa sổ con · chuyển tiêu điểm | [multiwin.go:394](../multiwin.go#L394) `activeOpenerWindowID`, [multiwin.go:1340](../multiwin.go#L1340) `handleSubWindowEvent` | — | [multiwin_test.go:1229](../multiwin_test.go#L1229) `TestMainInactiveWhileChildOwnsConversation` | PC báo thay đổi hiển thị cho cửa sổ chính và cập nhật ID cửa sổ có tiêu điểm. Go cập nhật cờ tiêu điểm theo ID trong sự kiện SDL. |
| <a id="native-8"></a>`@3370310` | Chụp màn hình · phím toàn hệ thống và cửa sổ đích | [screenshot_hotkeys_windows.go:69](../screenshot_hotkeys_windows.go#L69) `winScreenshotKeys.init`, [screenshot_hotkeys_windows.go:177](../screenshot_hotkeys_windows.go#L177) `winScreenshotKeys.press`, [screenshot_hotkeys.go:61](../screenshot_hotkeys.go#L61) `screenshotKeys.capture` | — | [screenshot_hotkeys_windows_test.go:122](../screenshot_hotkeys_windows_test.go#L122) `TestWinScreenshotHotkeyHiddenSDL`, [login_shortcuts_p6c_test.go:370](../login_shortcuts_p6c_test.go#L370) `TestShortcutsP6CAltDecodingAndAllGlobalShortcuts` | Ctrl+Alt+S và Ctrl+Alt+A là mặc định. Cả hai bản chuyển ID cửa sổ có tiêu điểm khi nhận phím. Test Go dùng Windows giả lập cho bước đăng ký và cửa sổ SDL ẩn để kiểm tra chuyển yêu cầu. |

## `study/pc-26.12.20/main-dist/mainless-worker.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-9"></a>`@386293` | Tệp Office · ảnh xem trước trên Windows | [message_cards.go:2043](../message_cards.go#L2043) `fileSVGAssetForExt` | — | [media_cards_p6a_test.go:619](../media_cards_p6a_test.go#L619) `TestP6AFileCard19SVGsRealProgressAndOSReveal` | PC tạo tệp tạm để lấy ảnh xem trước tài liệu Office qua qlWin rồi dọn tệp. Go chọn biểu tượng theo phần mở rộng ở nhánh này. Chưa thấy bước dựng ảnh tài liệu tương ứng. |
| <a id="native-10"></a>`@386949` | Tệp Office · ảnh xem trước trên macOS | — | — | — | PC gọi Quick Look tạo ảnh thu nhỏ với kích thước yêu cầu 600. Chưa thấy nhánh Go tương ứng trên macOS. |

## `study/pc-26.12.20/main-dist/migration.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-11"></a>`@778686` | Chuyển dữ liệu · ghi kết quả và lần thử | [profile_data.go:551](../profile_data.go#L551) `resolveProfileDir` | — | [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | PC ghi trạng thái, số lần thử và thời gian di chuyển. Go xử lý đường dẫn đang chờ khi mở hồ sơ ở lần khởi động sau. |
| <a id="native-12"></a>`@781095` | Chuyển dữ liệu · xử lý khác ổ đĩa | [profile_data.go:398](../profile_data.go#L398) `copyProfileTree`, [profile_data.go:472](../profile_data.go#L472) `migrateProfileData` | — | [profile_migration_test.go:256](../profile_migration_test.go#L256) `TestProfileMoveChecksSpaceAgainAtRestart`, [profile_data_test.go:26](../profile_data_test.go#L26) `TestProfileDataDirMovesOnlyOnNextOpen` | PC thử đổi tên trước, khi khác hệ thống tệp thì sao chép, giữ thời gian sửa đổi và xóa nguồn sau khi thành công. Go sao chép qua thư mục tạm và giữ bản cũ. |

## `study/pc-26.12.20/main-dist/preload-noti.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-13"></a>`@1210465` | Thông báo · tạo, đóng và nhận thao tác | [desktop.go:1722](../desktop.go#L1722) `desktopManager.dispatchNotification`, [desktop.go:1826](../desktop.go#L1826) `desktopManager.handleNotificationClick`, [notif_popup_windows.go:836](../notif_popup_windows.go#L836) `winPopupNotifyDriver.Show` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | PC có lệnh tạo, đóng và kênh riêng khi thông báo hiện, được bấm hoặc đóng. Go phân phối qua trình thông báo của hệ điều hành và xử lý lượt bấm theo ID. |

## `study/pc-26.12.20/main-dist/preload-render.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-14"></a>`@1178961` | Tải tệp · yêu cầu, phản hồi và hạn mức | [photo_session.go:55](../photo_session.go#L55) `downloadMediaFile`, [photo_saved.go:116](../photo_saved.go#L116) `savedPhotoCache.load` | — | [photo_session_test.go:37](../photo_session_test.go#L37) `TestPhotoSavedSessionDownloadReuseAndIsolation` | PC tách yêu cầu tải, phản hồi, tải ảnh thu nhỏ tạm và báo chạm hạn mức. Go tải tệp qua HTTP, cập nhật tiến độ và ghi nhận ảnh đã lưu theo phiên. |
| <a id="native-15"></a>`@1186284` | Chụp màn hình · nhận lệnh và kết quả | [screenshot_hotkeys.go:93](../screenshot_hotkeys.go#L93) `setScreenshotKey`, [screenshot_hotkeys.go:61](../screenshot_hotkeys.go#L61) `screenshotKeys.capture`, [crop.go:163](../crop.go#L163) `startScreenshot` | — | [screenshot_hotkeys_windows_test.go:72](../screenshot_hotkeys_windows_test.go#L72) `TestWinScreenshotSettingsWaitForRegistration`, [screenshot_hotkeys_windows_test.go:122](../screenshot_hotkeys_windows_test.go#L122) `TestWinScreenshotHotkeyHiddenSDL` | PC tách kết quả đăng ký, yêu cầu chụp, chấp nhận ảnh và thiếu quyền. Go trả kết quả đăng ký về SDL, nhận đúng chế độ chụp và bỏ qua yêu cầu cũ khi đổi phiên. |
| <a id="native-16"></a>`@1220134` | Nhận dạng chữ · giao diện gọi OCR | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR` | — | [ptv_p6c_test.go:164](../ptv_p6c_test.go#L164) `TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop` | PC có ba yêu cầu riêng để kiểm tra hỗ trợ, khởi động trước và nhận dạng. Go kiểm tra Tesseract khi cần. Test giao diện thay thế hàm nhận dạng. |

## `study/pc-26.12.20/main-dist/preload-shared-worker.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-17"></a>`@1271282` | Tác vụ nền · tiến độ, kết quả và hủy | [local_data.go:413](../local_data.go#L413) `exportLocalChat` | — | [local_data_test.go:191](../local_data_test.go#L191) `TestLocalDataExportJSONLAndCancellation` | PC có giao diện chung cho chạy, báo tiến độ, trả kết quả, đổi tham số và hủy tác vụ. Go có cơ chế tương tự theo từng việc, ví dụ kênh tiến độ và hủy khi xuất chat. |

## `study/pc-26.12.20/main-dist/preload-sqlite.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-18"></a>`@2736979` | SQLite · thu gọn WAL sau xuất dữ liệu | [archive.go:1215](../archive.go#L1215) `archive.close`, [local_data.go:301](../local_data.go#L301) `archive.CompactCache` | — | [storage_p2_test.go:21](../storage_p2_test.go#L21) `TestStorageP2PragmasAndWALTruncateOnClose` | PC chạy wal_checkpoint(TRUNCATE) trên bản xuất thành công rồi đóng kết nối. Go dùng cùng thao tác khi đóng kho hoặc thu gọn bộ nhớ đệm. |
| <a id="native-19"></a>`@2780169` | IndexedDB · phát hiện kết nối bị đóng bất thường | — | — | — | Trong gói preload SQLite cũng có bộ mở IndexedDB. Kết nối bị đóng bất thường sẽ kích hoạt kiểm tra hỏng dữ liệu IndexedDB. Go dùng SQLite cho kho hội thoại. |

## `study/pc-26.12.20/main-dist/second-instance.js`

**Đã đọc hết JS** · Sau phần khởi tạo Webpack, tiến trình phụ thử ghi mốc khởi động, bỏ qua lỗi ghi và thoát.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-4"></a>`@1187` | Mở ứng dụng lần hai | [main.go:165](../main.go#L165) `main`, [main.go:170](../main.go#L170) `main` | — | [perf_p3_test.go:588](../perf_p3_test.go#L588) `TestPerfP3SingleInstanceIPCRoundtrip` | Tiến trình phụ của PC ghi nhật ký rồi thoát. Go gửi lệnh đưa cửa sổ lên trước hoặc chuyển liên kết cho tiến trình chính. |

## `study/pc-26.12.20/main-dist/sentry.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-20"></a>`@962542` | Chẩn đoán · báo lỗi tiến trình | — | — | — | PC khởi tạo bộ báo lỗi theo cấu hình và chỉ bật tải báo cáo sự cố khi có cấu hình phù hợp. Chưa thấy tích hợp Sentry tương ứng trong Go. |

## `study/pc-26.12.20/main-dist/utility-process-media.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-21"></a>`@1645741` | Ảnh · giải mã JPEG XL trong tiến trình media | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL`, [photo_viewer.go:961](../photo_viewer.go#L961) `decodeViewerImage` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | PC có bộ giải mã JPEG XL và tác vụ chuyển ảnh đơn thành JPEG, kiểm tra kết quả rỗng. Go đổi một số đường dẫn JPEG XL sang JPEG trước khi tải. Chưa thấy bộ giải mã JPEG XL cục bộ. |
| <a id="native-22"></a>`@1649110` | Ảnh · đổi kích thước và định dạng | [paint.go:2434](../paint.go#L2434) `scaleImageHighQuality` | — | [r2_visual_sticker_test.go:157](../r2_visual_sticker_test.go#L157) `TestR2VisualSharpPhotosAvatarsAndProgressiveUpgrade` | PC đọc ảnh từ tệp, nhận kích thước, chất lượng, loại JPEG hoặc PNG và có thể ghi ra đích. Go có bước co ảnh khi vẽ. Hai luồng đầu ra khác nhau. |

## `study/pc-26.12.20/main-dist/utility-process-sqlite.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-23"></a>`@1799803` | SQLite · thử lại sau xử lý lỗi dữ liệu | — | — | — | PC phân biệt lỗi chuyển tiếp và trường hợp có thể thử lại, có các bước trước và sau xử lý dữ liệu hỏng. Chưa thấy bộ điều phối tương đương cho toàn kho Go. |
| <a id="native-24"></a>`@1842586` | SQLite · kiểm tra toàn vẹn | [transfer_v1_rows.go:266](../transfer_v1_rows.go#L266) `visitV1Database` | — | — | PC kiểm tra tệp tồn tại rồi chạy integrity_check trên cơ sở dữ liệu. Nhánh Go được dẫn dùng quick_check(1) cho dữ liệu nhập V1, phạm vi kiểm tra hẹp hơn. |

## `study/pc-26.12.20/native/nativelibs/db-cross-v4/dist/binding.js`

**Đã đọc hết JS** · Chọn thư viện bộ đọc theo nền tảng và kiến trúc, xuất đối tượng addon. Phạm vi chỉ gồm lớp JS.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="contracts-2"></a>`8` | Chọn thư viện đọc bản sao V1 trên Windows | [transfer_v1_host_windows.go:64](../transfer_v1_host_windows.go#L64) `installedV1Reader`, [transfer_v1_reader.go:197](../transfer_v1_reader.go#L197) `v1Process.unpack` | — | [transfer_v1_reader_test.go:18](../transfer_v1_reader_test.go#L18) `TestInstalledV1ReaderReadOnly` | JS phân biệt x64 với x86. Go chỉ hỗ trợ thư viện x64 đã kiểm tra trên Windows và dừng nếu không tìm được bản tương thích. |

## `study/pc-26.12.20/native/nativelibs/file-utilities/index.js`

**Đã đọc hết JS** · Chọn addon theo nền tảng, quét đồng bộ và bất đồng bộ với độ sâu mặc định khác nhau, hủy theo mã tác vụ, lọc glob và tạo hard link. Phạm vi chỉ gồm lớp JS.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="cycle31b-26"></a>`84` | Di chuyển dữ liệu · tránh trùng thư mục qua liên kết | [profile_data.go:139](../profile_data.go#L139) `validateProfileMoveTarget`, [profile_data.go:176](../profile_data.go#L176) `validateProfileDestination`, [single_instance_windows.go:27](../single_instance_windows.go#L27) `resolveExistingProfileDir` | — | [profile_move_isolation_test.go:313](../profile_move_isolation_test.go#L313) `TestProfileMoveDoesNotReplaceRootLink`, [profile_move_isolation_test.go:230](../profile_move_isolation_test.go#L230) `TestProfileMoveAliasSharesSourceLock` | JS gốc có lớp quét thư mục và xử lý liên kết. Go dùng đường dẫn thực để kiểm tra thư mục hồ sơ và khóa tiến trình trên Windows. Hai cách thực hiện chỉ tương ứng về mục đích. |
| <a id="runtime-15"></a>`139` | Tính dung lượng thư mục | [local_data.go:94](../local_data.go#L94) `dirSize`, [local_data.go:187](../local_data.go#L187) `archive.StorageBreakdown` | — | [storage_p2_test.go:644](../storage_p2_test.go#L644) `TestStorageP2StorageDirAndBreakdownIncludesUnlistedThreads` | JS trả kết quả bất đồng bộ, có thao tác hủy. Go đo theo thư mục với context. Chưa xác nhận các chế độ liên kết cứng. |

## `study/pc-26.12.20/native/nativelibs/file-utils/index.js`

**Đã đọc hết JS** · Chọn thư viện tệp theo nền tảng và kiến trúc. Trả lỗi nếu không hỗ trợ.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-16"></a>`4` | Chọn tiện ích tệp theo kiến trúc | — | — | — | Đoạn chọn thư viện nền theo hệ điều hành và kiến trúc. Không ghép với một API mạng. |

## `study/pc-26.12.20/native/nativelibs/index.js`

**Đã đọc hết JS** · Điểm nạp thư viện native theo nhu cầu. Có xử lý thiếu tiện ích tệp và một hàm thử không được gọi. Không bao gồm nội dung addon.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-14"></a>`13` | Điểm vào bộ đọc dữ liệu V1 | [transfer_v1_host_windows.go:64](../transfer_v1_host_windows.go#L64) `installedV1Reader`, [transfer_v1_worker.js:17](../transfer_v1_worker.js#L17) | — | [transfer_v1_reader_test.go:18](../transfer_v1_reader_test.go#L18) `TestInstalledV1ReaderReadOnly` | Bản PC tách bộ đọc dữ liệu điện thoại khỏi SQLite chung. Go chọn bộ đọc riêng cho container V1. |

## `study/pc-26.12.20/native/nativelibs/mp4thumb/index.js`

**Đã đọc hết JS** · 91 dòng JS chọn addon, tạo ảnh đại diện video, xử lý hoàn thành, lỗi và hủy theo mediaId. Chưa kiểm chứng mã native.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-17"></a>`49` | Tạo ảnh đại diện video | [attachment.go:555](../attachment.go#L555) `extractVideoPoster` | — | — | JS tạo ảnh từ video bằng MP4Thumb, có kích thước tối đa và mã media. Go dùng FFmpeg lấy khung đầu, có giới hạn thời gian. |
| <a id="controls-24"></a>`77` | Video · hủy yêu cầu tạo ảnh đại diện | [attachment.go:555](../attachment.go#L555) `extractVideoPoster`, [native_video.go:604](../native_video.go#L604) `extractPosterFrame` | — | [av_engine_test.go:347](../av_engine_test.go#L347) `TestMP4RealFFmpegSyntheticAndPoster` | JS hủy theo mã phương tiện. Go dùng context cho tiến trình FFmpeg. Bài thử này chỉ xác minh khung hình trong luồng phát. |

## `study/pc-26.12.20/native/nativelibs/os-sys-info/index.js`

**Đã đọc hết JS** · Chọn kiến trúc, lấy ảnh chụp tài nguyên cho danh sách tiến trình và báo ENOTSUPPORTED ở nền tảng chưa có addon. Go đo riêng tiến trình hiện tại.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-18"></a>`47` | Lấy thống kê tiến trình theo hệ điều hành | — | — | — | Đọc danh sách tiến trình theo PID ở lớp native. Chưa xác nhận phần tương ứng trong giao diện Go. |

## `study/pc-26.12.20/native/nativelibs/sqlite3/index.js`

**Đã đọc hết JS** · Chuyển tiếp sang module sqlite3 cùng thư mục.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-19"></a>`1` | Nạp thư viện SQLite | [archive.go:305](../archive.go#L305) `openArchiveContext` | — | [storage_p2_test.go:21](../storage_p2_test.go#L21) `TestStorageP2PragmasAndWALTruncateOnClose` | Điểm vào gói SQLite của PC. Go mở kho qua database/sql. |

## `study/pc-26.12.20/native/nativelibs/sqlite3/sqlite3-binding.js`

**Đã đọc hết JS** · Ghép đường dẫn binding, ghi thông tin chẩn đoán và xuất thư viện.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-20"></a>`1` | Chọn SQLite theo cấu hình nền tảng | [archive.go:305](../archive.go#L305) `openArchiveContext` | — | [storage_p2_test.go:21](../storage_p2_test.go#L21) `TestStorageP2PragmasAndWALTruncateOnClose` | JS dùng binding theo hệ điều hành và kiến trúc. Go không phụ thuộc addon SQLite của Electron. |

## `study/pc-26.12.20/native/nativelibs/sqlite3/sqlite3.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-21"></a>`67` | Chuẩn bị truy vấn trong kho tin | [archive.go:305](../archive.go#L305) `openArchiveContext`, [archive.go:850](../archive.go#L850) `archive.flushCombined` | — | [storage_p2_test.go:104](../storage_p2_test.go#L104) `TestStorageP2ReadDBConcurrencyNoStallBehindWriter` | JS bọc hàm chuẩn bị và thực hiện câu lệnh. Go tách đường ghi với đọc lịch sử, hai kho có lược đồ riêng. |

## `study/pc-26.12.20/native/nativelibs/sqlite3/trace.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-22"></a>`4` | Truy dấu câu gọi SQLite | — | — | — | Hàm thêm vị trí gọi khi chẩn đoán truy vấn. Chưa xác nhận có bộ bọc tương tự ở Go. |

## `study/pc-26.12.20/native/nativelibs/win-utils/index.js`

**Đã đọc hết JS** · Chọn tiện ích Windows x64 hoặc ia32, có nhánh nền tảng chưa hỗ trợ.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-23"></a>`3` | Chọn tiện ích Windows theo kiến trúc | — | — | — | JS chọn addon x64 hoặc ia32. Lớp nạp không đủ để gán mọi hành vi hệ điều hành cho một file Go. |

## `study/pc-26.12.20/native/nativelibs/zalo-helper/index.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-24"></a>`35` | Kiểm tra thành phần phụ trợ | [transfer_v1_host_windows.go:27](../transfer_v1_host_windows.go#L27) `verifyV1Component` | — | [transfer_v1_reader_test.go:18](../transfer_v1_reader_test.go#L18) `TestInstalledV1ReaderReadOnly` | Cả hai có thao tác kiểm tra tệp được phép chạy. Ở Go phạm vi này chỉ là thành phần phục vụ nhập V1. |

## `study/pc-26.12.20/native/nativelibs/zfile/index.js`

**Đã đọc hết JS** · Trên Windows gom các truy vấn đĩa đang chạy, kiểm tra thư mục và quyền đọc ghi. Nền tảng khác chỉ có hàm thay thế.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-25"></a>`29` | Dung lượng đĩa nơi lưu dữ liệu | [storage_volume_windows.go:7](../storage_volume_windows.go#L7) `archiveVolumeSpace`, [storage_volume_linux.go:7](../storage_volume_linux.go#L7) `archiveVolumeSpace`, [profile_data.go:615](../profile_data.go#L615) `checkProfileMoveSpace` | — | [settings_nav_parity_test.go:13](../settings_nav_parity_test.go#L13) `TestSettingsStorageIconReadsFreeVolumeSpace` | JS chia sẻ truy vấn dung lượng đang chạy. Go đọc ổ chứa dữ liệu để hiển thị và kiểm tra trước khi di chuyển. |

## `study/pc-26.12.20/native/nativelibs/zimage/index.js`

**Đã đọc hết JS** · 179 dòng JS chọn thư viện theo hệ điều hành và kiến trúc, đọc ảnh đầu vào và tạo thumbnail với giới hạn kích thước, định dạng hoặc chất lượng. Chưa kiểm chứng mã native.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-26"></a>`52` | Tạo ảnh thu nhỏ | [profiles.go:1011](../profiles.go#L1011) `decodePreviewContext`, [photo_preview_cache.go:260](../photo_preview_cache.go#L260) `resolvePhotoPreview` | — | [photo_large_test.go:33](../photo_large_test.go#L33) `TestPhotoPhoneSizePreviewBounded` | Bản gốc có đầu vào kích thước, định dạng và chất lượng. Go lấy kích thước vật lý cần vẽ để giới hạn ảnh giải mã. |
| <a id="controls-21"></a>`75` | Thumbnail · thay đổi kích thước và chất lượng | [profiles.go:1011](../profiles.go#L1011) `decodePreviewContext`, [photo_large.go:54](../photo_large.go#L54) `scalePhonePreview` | — | [photo_large_test.go:33](../photo_large_test.go#L33) `TestPhotoPhoneSizePreviewBounded` | Go giảm kích thước bản xem trước trong RAM. Chưa có đối ứng chính xác thao tác ghi ảnh thumbnailFs ra đường dẫn của plugin PC. |

## `study/pc-26.12.20/native/nativelibs/zjxl/index.js`

**Đã đọc hết JS** · 108 dòng JS bọc các thao tác JPEG XL, nén lại JPEG, giải mã nhiều ảnh và đổi kích thước theo giới hạn. Go chưa có codec cục bộ tương ứng. Chưa kiểm chứng mã native.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-27"></a>`21` | Đọc ảnh JPEG XL | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL`, [profiles.go:829](../profiles.go#L829) `fetchImageSizedStatus` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | Bản gốc có hàm giải mã JPEG XL sang JPEG. Go yêu cầu biến thể JPEG đối với URL phù hợp. Không bảo đảm máy chủ vẫn còn biến thể đó. |
| <a id="controls-22"></a>`75` | JPEG XL · giới hạn kích thước sau khi đổi ảnh | — | — | — | PC có hàm resizeJxlLimit. Chưa tìm thấy bộ chuyển mã JPEG XL cục bộ tương ứng trong Go. |
| <a id="controls-23"></a>`94` | JPEG XL · giải mã nhiều ảnh | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | Go có đường dùng biến thể JPEG khi được cung cấp. Phép thử chỉ xác minh phạm vi URL. Giải mã nhiều ảnh bằng addon vẫn là khác biệt. |

## `study/pc-26.12.20/native/nativelibs/zlang/index.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-28"></a>`109` | Tự nhận dạng ngôn ngữ | [media_tools.go:556](../media_tools.go#L556) `extractTranslatedText` | — | — | Bản gốc có phát hiện ngôn ngữ trên máy. Đoạn Go mới xử lý mã ngôn ngữ nhận về cùng kết quả dịch. |

## `study/pc-26.12.20/native/nativelibs/zocr/zocr.min.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="native-25"></a>`@11771` | OCR · cấu trúc kết quả dòng và từ | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR` | — | [ptv_p6c_test.go:164](../ptv_p6c_test.go#L164) `TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop` | Bộ nhận dạng gốc kiểm tra văn bản, tứ giác và điểm tin cậy. Chỉ giữ danh sách từ khi ghép lại khớp cả dòng. Go hiển thị văn bản thuần từ bộ nhận dạng. |
| <a id="native-26"></a>`@20018` | OCR · giới hạn chạy song song và thời gian chờ | [photo_ocr.go:62](../photo_ocr.go#L62) `photoViewer.runOCR`, [photo_ocr.go:101](../photo_ocr.go#L101) `photoViewer.pollOCR` | — | [photo_ocr_test.go:13](../photo_ocr_test.go#L13) `TestPhotoOCRNeverBlocksPaintOrLeaksAcrossSlides` | Nhánh macOS giới hạn một yêu cầu và thời gian chờ mặc định 30 giây. Go chạy Tesseract trên luồng nền, tối đa 8 giây. Hủy khi chuyển ảnh và chỉ hiện kết quả trong cửa sổ đã yêu cầu. |

## `study/pc-26.12.20/native/nativelibs/zwalker/index.js`

**Đã đọc hết JS** · Nạp bộ quét tương ứng nền tảng, xuất hàm quét và so sánh tham chiếu tin, tìm tệp mồ côi và thư mục trống. Chưa kiểm chứng phần native. Go chưa xóa tệp mồ côi theo cùng quy tắc.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="runtime-29"></a>`266` | Quét thư mục và tìm tệp không còn liên kết | [local_data.go:94](../local_data.go#L94) `dirSize` | — | [storage_p2_test.go:644](../storage_p2_test.go#L644) `TestStorageP2StorageDirAndBreakdownIncludesUnlistedThreads` | Đã ghép phần đo dung lượng thư mục. Chưa xác nhận logic xử lý tệp không còn liên kết, không suy từ việc quét sang xóa. |

## `study/pc-26.12.20/pc-dist/compact-app-pc.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-26"></a>`@126877` | Chat · chọn danh sách ảnh khi mở trình xem | [photo_viewer.go:582](../photo_viewer.go#L582) `openPhotoAt`, [photo_viewer.go:1591](../photo_viewer.go#L1591) `collectPhotoEntries` | — | [media_library_test.go:211](../media_library_test.go#L211) `TestPhotoViewerAlbumAndTimelineNavigation` | PC kiểm tra mã tin trong danh sách ảnh, nếu thiếu thì bắt đầu bằng riêng tin được chọn. Go dựng các mục từ trang chat và giữ mục hiện tại. |
| <a id="viewer-45"></a>`@7286417` | Bản nén · phân vùng nhấp thử lại | [photo_viewer_layout.go:39](../photo_viewer_layout.go#L39) `photoViewer.retryTarget` | — | [photo_viewer_parity_test.go:28](../photo_viewer_parity_test.go#L28) `TestViewerSmallImageAndCachedFailureSDL` | Đối chiếu với bản đọc được tại dòng 318817, quyền bấm thuộc biểu tượng con của khung lỗi. |
| <a id="viewer-46"></a>`@7333754` | Bản nén · trình mặc định | [photo_viewer.go:1500](../photo_viewer.go#L1500) `pollPhotoLocked`, [photo_viewer.go:2571](../photo_viewer.go#L2571) `photoViewer.draw` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Cụm IMAGE_VIEWER đầu tiên tương ứng với nhánh mặc định ở dòng 320940 và xác nhận lựa chọn tải lại. |
| <a id="viewer-47"></a>`@15293738` | Bản nén · thành phần ảnh tùy chọn | [photo_viewer.go:806](../photo_viewer.go#L806) `photoViewer.startFetch`, [photo_viewer.go:2571](../photo_viewer.go#L2571) `photoViewer.draw` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Cụm IMAGE_VIEWER thứ hai ứng với dòng 636325 của thành phần ảnh mới. Hai chỗ có lựa chọn tải khác nhau. |

## `study/pc-26.12.20/pc-dist/cpu-heavy-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-27"></a>`@36` | Khai báo worker chạy nền | — | — | — | Chỉ xác nhận khai báo Web Worker của gói. Phần xử lý bên trong nằm ngoài phạm vi rà soát nên chưa gán tệp Go. |

## `study/pc-26.12.20/pc-dist/dal-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-28"></a>`@23672` | Worker dữ liệu · phân luồng sự kiện | — | — | — | Lớp tiếp nhận tách thông điệp nội bộ trước khi chuyển sự kiện thường cho callback đã đăng ký. Đoạn này chưa xác định thao tác SQL nào. |

## `study/pc-26.12.20/pc-dist/lazy/13.2dc47a38c7c156c1b28c.js`

**Đã đọc hết JS** · 8/ir tra mã toàn cục cho cá nhân hoặc nhóm, xử lý me, lấy tên trong bộ nhớ rồi thử hồ sơ hoặc thông tin nhóm. Các nhánh trả rỗng khi không tìm thấy.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-4"></a>`@138` | Zinstant · tra mã người dùng và nhóm | [transfer_identity.go:104](../transfer_identity.go#L104) `zaloTransferAPI.lookupGlobalUsers`, [transfer_identity.go:260](../transfer_identity.go#L260) `zaloTransferAPI.ResolveGlobalGroupIDs` | [service_profile.go:1001](https://github.com/kami2k1/zalo-api/blob/main/service_profile.go#L1001) `ProfileService.DecryptGID`, [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | — | JS nhận diện chính người dùng qua me, chọn tra người hoặc nhóm theo cờ và trả chuỗi rỗng khi lỗi. Go có hai nhánh tra mã trong luồng chuyển lịch sử. Chưa thấy Zinstant gọi chúng. |

## `study/pc-26.12.20/pc-dist/lazy/18.2c0ab3b819ab43c80fef.js`

**Đã đọc hết JS** · 4oeT, UfRf và fc/q khai báo giao diện ghi số đo chuyển bảng, thời gian, lỗi đọc và thử lại. Chưa đưa bộ ghi số đo từ xa vào ứng dụng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-5"></a>`@953` | Đo lường · chuyển đổi bảng dữ liệu | — | — | — | Bộ đếm ghi riêng thành công và lỗi chuyển đổi từng bảng, kèm thời gian chạy. Đoạn này chỉ gửi số đo, chưa xác định phần chuyển dữ liệu tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/19.ce0771912f8d280a7011.js`

**Đã đọc hết JS** · 4i5M và zzdu đọc Zinstant V1 và V2, ghép item với pcItem, xử lý bundle_data, zinstant_msg và ba mã layoutPC. Đã kiểm dữ liệu thẻ tĩnh, chưa dựng trọn bộ mẫu động.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-6"></a>`@728` | Thẻ Zinstant V1 · dữ liệu riêng cho PC | [internal/inbox/card.go:2292](../internal/inbox/card.go#L2292) `TemplateCard.applyZinstantV1`, [message_cards_rich.go:3016](../message_cards_rich.go#L3016) `buildTemplateCard` | — | [internal/inbox/zinstant_pc_test.go:30](../internal/inbox/zinstant_pc_test.go#L30) `TestZinstantV1PCItemOnly`, [internal/inbox/zinstant_pc_test.go:41](../internal/inbox/zinstant_pc_test.go#L41) `TestZinstantV1PCOverridesAreShallow`, [internal/inbox/zinstant_pc_test.go:62](../internal/inbox/zinstant_pc_test.go#L62) `TestZinstantV1BadPCBundleAndOtherKinds` | JS ghép item với pcItem theo từng khóa và ghép riêng bundle_data, ưu tiên PC. Go đọc params dạng đối tượng hoặc chuỗi, ghép hai lớp và lấy nội dung tĩnh cho thẻ. Đã thử dữ liệu chỉ có trên PC, thay cả mảng và lỗi một phía. Chưa đối chiếu mẫu động tải từ xa. |
| <a id="chunks-7"></a>`@1280` | Thẻ Zinstant V1 · kiểu bố cục trên PC | [internal/inbox/card.go:2294](../internal/inbox/card.go#L2294) `TemplateCard.applyZinstantV1` | — | [internal/inbox/zinstant_pc_test.go:75](../internal/inbox/zinstant_pc_test.go#L75) `TestZinstantV1PCLayoutMetadata` | Khi pcItem có layoutPC, trường này ghi đè layoutType, kể cả giá trị 0. Go giữ chỉ số này trong dữ liệu thẻ. Chưa xác nhận cách vẽ riêng cho từng bố cục. |
| <a id="cycle31b-45"></a>`@4841` | Thẻ Zinstant · nội dung dành cho máy tính | [internal/inbox/card.go:2335](../internal/inbox/card.go#L2335) `TemplateCard.applyZinstantV2`, [internal/inbox/card.go:2351](../internal/inbox/card.go#L2351) `zinstantPreview` | — | [internal/inbox/zinstant_metadata_test.go:39](../internal/inbox/zinstant_metadata_test.go#L39) `TestZinstantV2MetadataFallback`, [internal/inbox/zinstant_metadata_test.go:51](../internal/inbox/zinstant_metadata_test.go#L51) `TestZinstantV2StaticRowsAndActionObject` | Nhận diện layoutPC và tách nội dung tĩnh khỏi cấu hình thẻ. Chưa nạp plugin và mẫu động. |

## `study/pc-26.12.20/pc-dist/lazy/20.2e49365378a9525619d5.js`

**Đã đọc hết JS** · 5JCb định nghĩa cấu hình plugin cho thẻ tin, giá trị mặc định, gộp nhiều hành động và giới hạn trả lời, đính kèm. Chưa có trình chạy plugin tương đương trong Go.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-8"></a>`@262` | Thẻ Zinstant · mở liên kết trong và ngoài ứng dụng | [message_cards_rich.go:3665](../message_cards_rich.go#L3665) `dispatchOAAction`, [message_cards_rich.go:3677](../message_cards_rich.go#L3677) `dispatchOAAction` | — | — | JS liệt kê hai loại hành động mở liên kết. Go phân nhánh mở liên kết trong ứng dụng và chuyển ra trình duyệt. Chỉ đối chiếu loại hành động ở đây. |

## `study/pc-26.12.20/pc-dist/lazy/21.f7e2ceb782db10d9a1da.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-9"></a>`@286` | Thẻ Zinstant · nhận dạng loại tin | [internal/inbox/card.go:352](../internal/inbox/card.go#L352) `MsgTypeFromCliMsgType` | [model/message.go:157](https://github.com/kami2k1/zalo-api/blob/main/model/message.go#L157) `MsgType.PCCliMsgType` | [internal/inbox/card_test.go:460](../internal/inbox/card_test.go#L460) `TestMsgTypeFromCliMsgTypeAllPCCodes` | Hàm nhận dạng so sánh đúng hằng MSG_ZINSTANT. Go phân biệt Zinstant và Zinstant V2 trong bộ chuyển đổi loại tin. Mốc này chỉ đối chiếu nhận dạng loại. |

## `study/pc-26.12.20/pc-dist/lazy/22.416c3c35c963cdc6b733.js`

**Đã đọc hết JS** · b7Wo duyệt JSON lồng nhau, giữ số nguyên dài ở dạng chuỗi và trả lại đầu vào nếu không phân tích được. Go đọc trực tiếp từng trường ID.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-10"></a>`@249` | Dữ liệu JSON · giữ chính xác số nguyên lớn | — | [model/id.go:46](https://github.com/kami2k1/zalo-api/blob/main/model/id.go#L46) `ID.UnmarshalJSON` | [archive_test.go:191](../archive_test.go#L191) `TestArchiveAll24CardTypesAndLargeIDsRoundTrip` | Hàm đọc JSON có nhánh giữ số nguyên vượt độ chính xác an toàn ở dạng chuỗi. Kiểu ID của core giữ nguyên chữ số khi nhận số hoặc chuỗi. Test liên quan chỉ kiểm tra ID qua kho tin. |

## `study/pc-26.12.20/pc-dist/lazy/48.c68581560773f1f8eb9f.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-11"></a>`@299` | Đo hiệu năng · đồ thị FPS thu gọn | — | — | — | Khi có hơn 16 mẫu, đồ thị thu gọn chỉ lấy 16 cột FPS mới nhất. Đây là công cụ đo hiệu năng. |

## `study/pc-26.12.20/pc-dist/lazy/49.cf60f5040cbbc209daa9.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-12"></a>`@852` | Đo hiệu năng · lấy mẫu FPS | — | — | — | Đếm khung qua requestAnimationFrame, tính FPS từ thời gian trung bình và chèn mẫu 0 khi gián đoạn đủ lâu. Đoạn này phục vụ đo lường. |

## `study/pc-26.12.20/pc-dist/lazy/5.6db33b19671bf84a44a5.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-2"></a>`@2256` | Thư viện React · cập nhật trạng thái | — | — | — | React kiểm tra kiểu đối số của setState trước khi chuyển yêu cầu cho updater. Đây là thư viện dựng giao diện, chưa có đối ứng trực tiếp trong SDL. |

## `study/pc-26.12.20/pc-dist/lazy/50.4c1c26c299c043e04ae1.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-13"></a>`@1133` | Đăng nhập · chọn ngôn ngữ | [login.go:90](../login.go#L90) `setLoginLang`, [login.go:970](../login.go#L970) `handleLoginClick` | — | [login_shortcuts_p6c_test.go:227](../login_shortcuts_p6c_test.go#L227) `TestLoginP6CExpiredQRHoldMaskScopedRetryAndRateLimitCountdown` | Menu đánh dấu ngôn ngữ đang dùng, cho chọn tiếng Việt hoặc tiếng Anh, đổi ngôn ngữ rồi đóng menu. Go có hai lựa chọn tương ứng. Test kiểm tra thao tác trên cả hai dòng. |

## `study/pc-26.12.20/pc-dist/lazy/51.74d25008bd10c90a18f1.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-14"></a>`@102` | Thư viện Sentry · phản hồi và đo lường | — | — | — | Gói xuất các tích hợp phản hồi đồng bộ và bất đồng bộ của Sentry. Việc xuất thư viện chưa cho biết giao diện phản hồi nào được bật. |

## `study/pc-26.12.20/pc-dist/lazy/52.425c72181c2e75bfd5ee.js`

**Đã đọc hết JS** · 2CG1 điều khiển công cụ nội bộ ghi FPS, báo khung thấp nhất, thời gian phục hồi và số đo trước sau. Không có nút ghi tương ứng ở giao diện chat thường.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-15"></a>`@382` | Công cụ đo · ghi một khoảng FPS | — | — | — | Khi bắt đầu, công cụ kết thúc phiên ghi cũ rồi đăng ký và khởi chạy phiên mới. Nút kết thúc gọi end trên phiên hiện tại. |

## `study/pc-26.12.20/pc-dist/lazy/53.d4defcc3c81cd7dddec8.js`

**Đã đọc hết JS** · IODd bắt đầu và dừng đo RAM renderer, mặc định cảnh báo ở 600 MB và 1 GB, có chú giải khi rê chuột. Hai ngưỡng này không phải giới hạn lưu trữ đồng bộ.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-16"></a>`@201` | Công cụ đo · bộ nhớ tiến trình | — | — | — | Bảng đo khởi động theo dõi khi hiện, dừng khi gỡ và dùng ngưỡng mặc định 600 MB, 1 GB để cảnh báo. Đây là ngưỡng hiển thị của công cụ đo. |

## `study/pc-26.12.20/pc-dist/lazy/54.a99a0a4d732ca0f79b59.js`

**Đã đọc hết JS** · yUIi ánh xạ thao tác thẻ sang mở bảng phải, ảnh, khảo sát, sao chép, liên kết và thông báo theo ngôn ngữ. Go đã kiểm một số thao tác tĩnh và đường từ chối hành động lạ.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-17"></a>`@926` | Thẻ Zinstant · thực hiện nhiều hành động | [message_cards_rich.go:3558](../message_cards_rich.go#L3558) `dispatchOAAction` | — | — | JS chỉ duyệt actionLists khi số phần tử nằm trong giới hạn cấu hình, rồi chuyển từng mục cho bộ xử lý hành động. Go có bộ xử lý từng hành động OA. Chưa thấy bước đọc và chạy cả actionLists. |
| <a id="cycle31b-46"></a>`@3800` | Thẻ Zinstant · chỉ sao chép hoặc mở liên kết khi bấm | [message_cards_rich.go:3517](../message_cards_rich.go#L3517) `zinstantClick` | — | [zinstant_pc_actions_test.go:40](../zinstant_pc_actions_test.go#L40) `TestZinstantPCActionsByClickOnly`, [zinstant_pc_actions_test.go:153](../zinstant_pc_actions_test.go#L153) `TestZinstantPCNoUnknownLinkFallback`, [zinstant_pc_actions_test.go:140](../zinstant_pc_actions_test.go#L140) `TestZinstantPCNoSyntheticFooterOrRawMetadata` | Tách thao tác sao chép, đường dẫn và thao tác không hỗ trợ. Không tạo thêm nút chi tiết khi thẻ không khai báo hành động. |

## `study/pc-26.12.20/pc-dist/lazy/55.a4a1df22018a8a9e648c.js`

**Đã đọc hết JS** · fzc/ định nghĩa thống kê lượt hiển thị, nhấn và thời gian tải, xử lý, vẽ mẫu Zinstant. Bộ đo được tách khỏi việc thực thi hành động thẻ.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-18"></a>`@248` | Đo lường Zinstant · lượt hiển thị | — | — | — | Hàm ghi lượt hiển thị kiểm tra trường theo dõi và mã dữ liệu thẻ trước khi chuyển sự kiện cho bộ ghi số liệu. |

## `study/pc-26.12.20/pc-dist/lazy/56.23ed8cb9ace774c4b679.js`

**Đã đọc hết JS** · TRf6 kiểm tra điều kiện nền tảng, thuộc tính nhóm, chính chủ, thời điểm, mạng, thông tin doanh nghiệp, đóng thẻ và phiên bản. Kết quả có ba trạng thái. Go chưa chạy tập điều kiện động này.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-19"></a>`@698` | Thẻ Zinstant · điều kiện nền tảng | — | — | — | Điều kiện nhận mảng hoặc chuỗi JSON rồi kiểm tra có giá trị pc trong danh sách. Đầu vào sai kiểu có nhánh riêng. Chưa thấy bộ đánh giá điều kiện Zinstant tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/57.1fb06ab006d6996f1268.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-20"></a>`@1292` | Thẻ Zinstant · yêu cầu dữ liệu của thẻ | — | — | — | Một nhánh gửi yêu cầu dữ liệu kèm giới hạn thời gian 10 giây và giới hạn kích thước phản hồi. Chưa xác định hàm Go cùng mục đích. Giới hạn này chỉ thuộc nhánh tải dữ liệu thẻ. |

## `study/pc-26.12.20/pc-dist/lazy/58.1736df8991e2a4b1ec56.js`

**Đã đọc hết JS** · lNIL quản lý hộp thoại Zinstant, trả lỗi nếu một hộp đã hiện, phân biệt đồng ý và hủy, có luồng thông báo ngắn.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-21"></a>`@320` | Thẻ Zinstant · hộp xác nhận | — | — | — | Chặn mở chồng hai hộp, lấy nhãn nút theo chỉ số 1 và 2, bỏ qua bấm bên ngoài rồi trả chỉ số nút đã chọn. Chưa thấy cầu nối hộp xác nhận từ thẻ sang Go. |

## `study/pc-26.12.20/pc-dist/lazy/59.bd41d235947be6cdca8d.js`

**Đã đọc hết JS** · /Z2m cấp tên và ảnh người hoặc nhóm, giờ hệ thống và máy chủ, trạng thái doanh nghiệp, ngày hết hạn và kích thước hiển thị. Chưa có đủ biến động tương ứng ở Go.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-22"></a>`@1198` | Thẻ Zinstant · ảnh đại diện dự phòng | [profiles.go:673](../profiles.go#L673) `avatarInitials`, [profiles.go:726](../profiles.go#L726) `drawFallbackAvatar` | — | [profiles_test.go:273](../profiles_test.go#L273) `TestAvatarUIDIdentitySameDisplayNameNoCollision` | Khi lệnh tra ảnh liên hệ thiếu ảnh, JS tạo ảnh 72 × 72 từ chữ cái trong tên. Go có phần tạo chữ viết tắt cho ảnh đại diện, chưa xác minh lệnh truy vấn từ thẻ. |

## `study/pc-26.12.20/pc-dist/lazy/6.b522ac273edc506147a9.js`

**Đã đọc hết JS** · u3Jf tạo bảng React, hàng tiêu đề, hàng nội dung, ô, đường viền và căn lề. Chưa có lớp Go tương đương riêng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-3"></a>`@682` | Thành phần React · ô bảng | — | — | — | Ô bảng thêm lớp viền, căn giữa ngang và căn giữa dọc theo ba tùy chọn riêng. Chưa xác định màn hình nào của Go dùng cùng quy tắc. |

## `study/pc-26.12.20/pc-dist/lazy/60.d2a25108267cebffc9de.js`

**Đã đọc hết JS** · 8gff lấy mốc thời gian nền tảng từ getTimeNow. Không tự thực hiện gọi mạng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-23"></a>`@104` | Tiện ích Zinstant · đọc thời gian nền tảng | — | — | — | Hàm getTimePlatform chuyển thẳng yêu cầu cho getTimeNow của nền tảng. Chưa xác định đối ứng riêng của bộ thực thi thẻ trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/61.314f5ea12a9aafe6a975.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-24"></a>`@339` | Công cụ thử nghiệm · mô phỏng thẻ Zinstant V2 lỗi | — | — | — | Công tắc mặc định tắt. Khi bật, công cụ chỉ thay dữ liệu mô phỏng cho loại Zinstant V2. Đây là tiện ích thử lỗi của bản gốc. |

## `study/pc-26.12.20/pc-dist/lazy/62.8a5750b0b6fd8e8c7671.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-25"></a>`@382` | Công cụ thử nghiệm · chặn luồng tin mẫu | — | — | — | Khi có công cụ gỡ lỗi bật, bộ xử lý duyệt toàn bộ tin, rồi thay bản tương ứng trong từng danh sách theo mã tin. Đây là đường chạy thử nghiệm. |

## `study/pc-26.12.20/pc-dist/lazy/63.0ca9eb734055b10813bb.js`

**Đã đọc hết JS** · B3XN đăng ký hai bộ đọc từ chunk 19. Hành vi ghép nội dung nằm ở các bộ đọc riêng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-26"></a>`@95` | Nạp bộ đọc thẻ Zinstant V1 và V2 | — | — | — | Điểm vào Webpack nạp hai module 4i5M và zzdu được định nghĩa ở gói 19. Phần đọc thẻ được đối chiếu tại gói đó. |

## `study/pc-26.12.20/pc-dist/lazy/64.d83b832158dbd713a1be.js`

**Đã đọc hết JS** · MZMk vẽ biểu tượng khóa đóng SVG 16 px với màu của phần tử cha. Tệp này không có thao tác đổi trạng thái khóa.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-27"></a>`@187` | Biểu tượng · trạng thái tin được mã hóa | — | — | — | Thành phần SVG 16 × 16 dùng màu chữ hiện hành. compact-app-pc.pretty.js dòng 902603 chọn biểu tượng này ở nhánh nhãn tin đã mã hóa. Chỉ đối chiếu hiển thị. |

## `study/pc-26.12.20/pc-dist/lazy/65.4193ce6d4f687432d9b5.js`

**Đã đọc hết JS** · U3n1 vẽ biểu tượng khóa mở SVG 16 px với màu của phần tử cha. Logic bấm và xác thực nằm ở màn hình sử dụng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-28"></a>`@187` | Biểu tượng · trạng thái tin chưa mã hóa | — | — | — | Thành phần SVG 16 × 16 dùng màu chữ hiện hành. compact-app-pc.pretty.js dòng 902604 chọn biểu tượng này ở nhánh nhãn tin chưa mã hóa. Chỉ đối chiếu hiển thị. |

## `study/pc-26.12.20/pc-dist/lazy/66.d19b4c49355c8c622fc0.js`

**Đã đọc hết JS** · w3JL thêm và bỏ lớp CSS CUSTOM trên phần tử đích, mặc định là body. Là tiện ích hiển thị React.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-29"></a>`@263` | Giao diện · chủ đề tùy chỉnh | — | — | — | Thành phần thêm lớp giao diện tùy chỉnh vào cửa sổ đích rồi gỡ lớp khi đóng. Chưa xác định chủ đề tùy chỉnh tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/67.303743f81926233d46af.js`

**Đã đọc hết JS** · Ub+V điều khiển lớp giao diện tối, hẹn gọi lại sau 5 giây và khôi phục phần đầu giao diện sáng.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-30"></a>`@336` | Giao diện · chủ đề tối | [settings_modal.go:263](../settings_modal.go#L263) `resolveThemeMode` | — | [settings_prof_p5_test.go:240](../settings_prof_p5_test.go#L240) `TestSettingsP5ThemeCardsOSDetectionAndAvatarBgDarkDisable` | Thành phần đặt lớp tối trên cửa sổ và đổi phần đầu trang sang giao diện tối, khi gỡ thì khôi phục kiểu sáng. Go chọn bảng màu sáng, tối hoặc theo Windows. Chưa đối chiếu quá trình đổi màu từng cửa sổ. |

## `study/pc-26.12.20/pc-dist/lazy/68.3dcdc2e469c42519ca9f.js`

**Đã đọc hết JS** · 9qq0 vẽ lời mời chuyển từ web sang PC, lấy địa chỉ tải, xử lý đóng và ghi nhận trạng thái đã ẩn. Đây là thành phần riêng cho web.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-31"></a>`@972` | Bản web · dải nhắc tải ứng dụng PC | — | — | — | Nút tải lấy địa chỉ bộ cài PC rồi đóng dải nhắc và mở trang tải. Nút đóng chỉ ẩn dải nhắc. Đây là giao diện dành cho bản web. |

## `study/pc-26.12.20/pc-dist/lazy/69.d129e07f5a2d144506cb.js`

**Đã đọc hết JS** · o/8W nhận văn bản và chạy parseMessage khi nhấn Enter hoặc Run, hiển thị JSON ở khung chỉ đọc. Bộ phân tích thật nằm ở P6UB, đây là màn hình thử dành cho phát triển.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-32"></a>`@317` | Công cụ thử nghiệm · phát hiện liên kết | — | — | — | Ô thử nhận văn bản nhiều dòng và gọi thao tác kiểm tra khi nhấn Enter. Đây là màn gỡ lỗi, chưa thể suy ra quy tắc nhận dạng liên kết trong ô soạn tin. |

## `study/pc-26.12.20/pc-dist/lazy/70.71c05fe991828ca17469.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-33"></a>`@594` | Công cụ thử nghiệm · giả lập trạng thái cấm nhóm | — | — | — | Màn gỡ lỗi đọc danh sách nhóm và trạng thái thử nghiệm từ bộ nhớ cục bộ. Đoạn này chưa cho biết điều kiện rời nhóm hoặc lỗi API của tài khoản thật. |

## `study/pc-26.12.20/pc-dist/lazy/71.3f430061693ad14d19dd.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-34"></a>`@3590` | Công cụ gỡ lỗi · tệp cục bộ của tin | — | — | — | Màn thông tin chẩn đoán lấy đường dẫn từ kết quả kiểm tra tệp và truy vấn cờ trạng thái tin. Đoạn này phục vụ kiểm tra nội bộ. |

## `study/pc-26.12.20/pc-dist/lazy/72.84cd198315feefa608d9.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-35"></a>`@5001` | Công cụ gỡ lỗi · thông tin sticker | — | — | — | Khi tin là sticker, màn chẩn đoán lấy song song thông tin bộ và từng sticker theo mã. Đoạn này chưa cho biết cách gợi ý hoặc chạy hoạt ảnh trong ô soạn. |

## `study/pc-26.12.20/pc-dist/lazy/73.57a2a597d70931d81de9.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-36"></a>`@3356` | Công cụ gỡ lỗi · thông tin tin trên đám mây | — | — | — | Màn chẩn đoán chỉ nhận các loại tin trong danh sách được hỗ trợ, sau đó truy vấn mục tương ứng trên đám mây. Đoạn này chưa cho biết cách tải lịch sử hội thoại. |

## `study/pc-26.12.20/pc-dist/lazy/74.459066c64e07f9703bb4.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="chunks-37"></a>`@1895` | Công cụ thử nghiệm · danh sách và thụt dòng | [richtext.go:102](../richtext.go#L102) `parseStyle`, [richtext.go:565](../richtext.go#L565) `draftEditor.toggleStyle` | — | [composer_p6b_test.go:259](../composer_p6b_test.go#L259) `TestComposerP6BInlineRTFModeToolsAndRendering` | Trình thử bố cục cảnh báo riêng cho danh sách quá sâu và đoạn văn thụt quá mức. Go nhận các mã lst_1, lst_2 và ind_ khi soạn. Chưa xác minh giới hạn độ sâu thực tế của bản gốc. |

## `study/pc-26.12.20/pc-dist/lazy/ai-translation-language-model.26cb6b2251f21595afbe.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-2"></a>`@658894` | Dịch · nhận diện ngôn ngữ tại máy | [media_tools.go:562](../media_tools.go#L562) `extractTranslatedText` | — | [links_tools_test.go:458](../links_tools_test.go#L458) `TestTranslateLanguagesAndManualFlow` | Hàm nhận diện chuẩn hóa văn bản theo NFC và trả về độ tin cậy cùng điểm số. Go đọc ngôn ngữ nguồn từ phản hồi dịch. Chưa thấy mô hình cục bộ tương ứng. |

## `study/pc-26.12.20/pc-dist/lazy/countries.21aa61f7ae80a9c8f3cc.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-3"></a>`@111` | Danh mục quốc gia và mã gọi | — | — | — | Dữ liệu tĩnh gồm mã điện thoại, mã ISO và tên quốc gia. Chưa xác định màn hình Go dùng cùng bảng. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker-znotification.b1cc92ea190930e1f9a5.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-4"></a>`@40025` | Đo số khung hình theo tác vụ | — | — | — | Bộ giám sát gửi mẫu FPS kèm tên tiến trình và tác vụ. Chưa xác định bộ thu số liệu tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-main-startup-shared-worker.80680317b79fefd9f122.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="refresh-7"></a>`@3173406` | Danh sách nhóm · liên kết mã toàn cục với mã trên PC | [transfer_identity.go:150](../transfer_identity.go#L150) `groupTransferID`, [transfer_identity.go:44](../transfer_identity.go#L44) `transferIdentityCache.publishGroups`, [directory.go:330](../directory.go#L330) `loadGroups` | [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [transfer_group_binding_test.go:72](../transfer_group_binding_test.go#L72) `TestGroupTransferIDRejectsNonScalarJSON`, [transfer_group_binding_test.go:12](../transfer_group_binding_test.go#L12) `TestLegacyGroupBindingRequiresConsistentDirectory` | PC tạo danh sách tra cứu từ cặp globalId và userId của nhóm. Go chỉ công bố danh sách đầy đủ và loại ánh xạ mâu thuẫn. |
| <a id="refresh-8"></a>`@3183867` | Danh sách nhóm · mã chưa có trong bộ nhớ | [transfer_identity.go:183](../transfer_identity.go#L183) `zaloTransferAPI.groupDirectorySince`, [transfer_identity.go:264](../transfer_identity.go#L264) `zaloTransferAPI.resolveGroupsSince` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [transfer_v2_groups_test.go:295](../transfer_v2_groups_test.go#L295) `TestV2DirectoryRetryPreservesNewerSnapshot` | Không có mã tương ứng thì chưa thể ghép. Go giữ bản vừa công bố nếu yêu cầu cũ trả về muộn. |
| <a id="continuity-24"></a>`@3519418` | V2 · phân biệt hoàn tất, hủy chủ động và tắt ứng dụng | [transfer_recovery.go:19](../transfer_recovery.go#L19) `TransferCheckpoint.needsCompletionACK`, [phone_transfer.go:5742](../phone_transfer.go#L5742) `PhoneTransferManager.abortWithError`, [transfer_reprepare.go:354](../transfer_reprepare.go#L354) `PhoneTransferManager.commitCompletedV2` | — | [phone_transfer_restart_ack_test.go:87](../phone_transfer_restart_ack_test.go#L87) `TestV2ShutdownDuringACKNeverSendsContradictoryCancellation`, [phone_transfer_restart_ack_test.go:344](../phone_transfer_restart_ack_test.go#L344) `TestV2CancelDuringCommitCannotLeaveRetryableSuccessOnDisk` | Phiên đã hủy không quay lại trạng thái cần xác nhận thành công. Tắt ứng dụng đúng lúc ghi xong vẫn giữ thông tin cần thiết để xử lý tiếp. |
| <a id="receipts-19"></a>`@4362256` | My Documents · đối chiếu bản đệm với lịch sử | [document_history.go:23](../document_history.go#L23) `sameDocumentFallback`, [document_history.go:53](../document_history.go#L53) `archive.reconcileDocumentFallbacks` | — | [document_reconcile_guard_test.go:24](../document_reconcile_guard_test.go#L24) `TestMyDocumentsGuardSameLabelIsNotIdentity` | Khóa gộp hiển thị trên PC không chứng minh hai bản có thể thay thế trong kho. Go giữ nguyên khi chỉ trùng nhãn, thiếu nội dung hay khác trích dẫn. |
| <a id="receipts-20"></a>`@4362695` | My Documents · kiểm tra cặp tác giả và mã thiết bị | [document_history.go:23](../document_history.go#L23) `sameDocumentFallback`, [document_identity_probe_test.go:656](../document_identity_probe_test.go#L656) `scanDocumentIdentity` | — | [document_identity_probe_test.go:908](../document_identity_probe_test.go#L908) `TestDocumentIdentityProbeSevenLocalRows` | Đối chiếu theo cliMsgId và tác giả. Kiểm tra chỉ đọc đếm riêng dòng điều khiển, bản tạm và mã chính thức. |
| <a id="refresh-9"></a>`@5126215` | Danh sách nhóm · tra nhiều mã | [transfer_identity.go:264](../transfer_identity.go#L264) `zaloTransferAPI.resolveGroupsSince` | [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [transfer_v2_groups_test.go:69](../transfer_v2_groups_test.go#L69) `TestV2ConversationGroupLookupOnlyRetriesGaps`, [transfer_group_binding_test.go:12](../transfer_group_binding_test.go#L12) `TestLegacyGroupBindingRequiresConsistentDirectory` | Bảng kết quả chỉ chứa các mã có mặt trong danh sách. Vẫn giữ mã gốc để yêu cầu đúng hội thoại từ điện thoại. |
| <a id="continuity-38"></a>`@5669320` | My Documents · tra lại tin đích khi tìm tệp | [chooser.go:177](../chooser.go#L177) `fetchOffPageMessages`, [cloud.go:522](../cloud.go#L522) `fetchCloudRangeV2` | [service_cloud.go:438](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L438) `CloudService.FetchRangeV2` | — | Bản PC thử tra trong kho và yêu cầu nhảy tới tin. Go có đường đọc theo mã tin nhưng điều này chưa xác nhận mọi ảnh 404 đều lấy lại được. Không chọn đại một ảnh ở tin lân cận. |
| <a id="viewer-48"></a>`@6203203` | Gói tải chung · chế độ xem ảnh | [photo_viewer.go:1500](../photo_viewer.go#L1500) `pollPhotoLocked`, [photo_viewer.go:2571](../photo_viewer.go#L2571) `photoViewer.draw` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Gói dùng chung cho các màn hình cũng chứa component IMAGE_VIEWER đi cùng retryWhenOnline và noPreviewThumb. |
| <a id="receipts-13"></a>`@8277678` | Mã tạm · định dạng có chỉ số khi thiếu mã gốc | [internal/inbox/provisional.go:12](../internal/inbox/provisional.go#L12) `IsProvisionalID`, [cloud.go:443](../cloud.go#L443) `collectLocalGlobalMsgIDs`, [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors` | — | [receipt_provisional_test.go:43](../receipt_provisional_test.go#L43) `TestProvisionalIDNeverSentAsLastMessage` | PC thêm chỉ số có ít nhất ba chữ số. Go nhận diện dạng này và bản cũ lưu mã thiết bị thay mã tin. Việc sinh đủ các biến thể ID vẫn cần đối chiếu. |
| <a id="receipts-14"></a>`@10028157` | Tải trước · mã cục bộ chưa thể làm mốc lịch sử | [profiles.go:233](../profiles.go#L233) `preloadLastMsgCursors`, [internal/inbox/provisional.go:8](../internal/inbox/provisional.go#L8) `Message.HasProvisionalID` | — | [receipt_provisional_test.go:43](../receipt_provisional_test.go#L43) `TestProvisionalIDNeverSentAsLastMessage` | PC loại các mã giả. Test đã bao phủ dạng số có chỉ số và dạng trùng mã thiết bị, chưa bao phủ mọi ký hiệu của PC. |
| <a id="renderer-5"></a>`@10181977` | Trình ảnh · duyệt hai phía quanh ảnh đang mở | [photo_viewer.go:1703](../photo_viewer.go#L1703) `photoViewer.neighborEntries`, [photo_neighbors.go:35](../photo_neighbors.go#L35) `readPhotoNeighbors`, [panel_photo_source.go:51](../panel_photo_source.go#L51) `panelPhotoSource.neighbors` | — | [photo_neighbors_test.go:63](../photo_neighbors_test.go#L63) `TestPhotoOldAnchorStillHasBothNeighborsAfterSwitchingThreads`, [photo_neighbors_test.go:110](../photo_neighbors_test.go#L110) `TestPhotoNeighborsNeverOverwriteFilteredPanel` | Nhánh cũ đọc chỉ mục ảnh theo hai chiều quanh mã tin, lọc thành viên, ngày, tên, đuôi tệp và loại điểm trùng. Go quét hai phía trong kho cục bộ và giữ riêng danh sách đã lọc của bảng bên. |
| <a id="renderer-43"></a>`@10327702` | Thời hạn của trích dẫn · xử lý dùng chung | [transfer_v1_rows.go:627](../transfer_v1_rows.go#L627) `v1PermanentQuote`, [sync_v2_proto.go:1461](../sync_v2_proto.go#L1461) `Sync2MessageChunkToTransferEntries` | — | [transfer_v1_quote_expiry_test.go:14](../transfer_v1_quote_expiry_test.go#L14) `TestV1QuoteExpiryArchive`, [sync_v2_quote_expiry_test.go:13](../sync_v2_quote_expiry_test.go#L13) `TestSyncV2QuoteExpiryArchive` | Hàm lập lịch sử dụng mốc thời gian và TTL riêng của trích dẫn. Go loại trích dẫn tạm khỏi kho khi nhập V1 và V2. Chưa kiểm tra tần suất trường này xuất hiện trong gói thật. |
| <a id="viewer-49"></a>`@10631812` | Gói tải chung · độ trễ vòng tải | [photo_viewer_layout.go:10](../photo_viewer_layout.go#L10) `viewerLoadingDelay` | — | [photo_viewer_parity_test.go:112](../photo_viewer_parity_test.go#L112) `TestViewerSpinnerDeadlineAndFailureControls` | Xác nhận giá trị dự phòng 400 mili giây ở bản nén của gói dùng chung. |
| <a id="refresh-10"></a>`@11490309` | V2 · nhận diện đúng hội thoại và My Documents | [sync_v2_proto.go:92](../sync_v2_proto.go#L92) `Sync2Conversation.PartitionKey`, [sync_v2_proto.go:1292](../sync_v2_proto.go#L1292) `ParseSync2PartitionID`, [phone_transfer.go:5087](../phone_transfer.go#L5087) `PhoneTransferManager.resolveSync2GlobalIDs`, [transfer_reprepare.go:186](../transfer_reprepare.go#L186) `PhoneTransferManager.ensureSyncV2SendToMePartition` | — | [transfer_v2_identity_regression_test.go:11](../transfer_v2_identity_regression_test.go#L11) `TestV2PartitionRemovesExactlyOneNamespace`, [transfer_v2_identity_regression_test.go:36](../transfer_v2_identity_regression_test.go#L36) `TestV2TypedOpaqueGroupsAndDocumentsRemainDistinct` | Tên loại hội thoại được nối với mã đầy đủ. Sau group/ hoặc oneone/ vẫn phải giữ chữ g hoặc u của mã. Cặp g123 và 123 có thể là hai nhóm khác nhau. |
| <a id="continuity-39"></a>`@11890720` | Ảnh · phân biệt My Documents và zCloud | [cloud.go:101](../cloud.go#L101) `isCloudOfMeThread`, [photo_viewer_refresh.go:26](../photo_viewer_refresh.go#L26) `photoViewer.refreshPhotoSources` | — | [photo_viewer_refresh_test.go:32](../photo_viewer_refresh_test.go#L32) `TestPhotoViewerRetryUsesCurrentMessageMetadata` | JS kiểm tra hội thoại gửi cho chính mình trước khi xét quyền zCloud. Go có bước tìm lại nguồn trong chat và kho đã nhận. Chưa có đối ứng cho dịch vụ cấp đường dẫn của zCloud trả phí. |
| <a id="receipts-21"></a>`@12348239` | My Documents · kiểm tra bản từ máy chủ trước khi gộp | [document_history.go:53](../document_history.go#L53) `archive.reconcileDocumentFallbacks` | — | [document_reconcile_guard_test.go:120](../document_reconcile_guard_test.go#L120) `TestMyDocumentsGuardUniqueAuthoritativeCopy` | Bản gốc ưu tiên danh sách máy chủ khi dựng trang. Go chỉ thay ghi chú văn bản tạm bằng bản chính thức duy nhất có đủ bằng chứng. |
| <a id="receipts-22"></a>`@12348729` | My Documents · giữ dòng chỉ có trên máy | [document_history.go:53](../document_history.go#L53) `archive.reconcileDocumentFallbacks` | — | [document_reconcile_guard_test.go:67](../document_reconcile_guard_test.go#L67) `TestMyDocumentsGuardBoundedWindowAndRollback` | Giữ bản cũ khi không rõ danh tính, vượt giới hạn đối chiếu hoặc giao dịch ghi mốc bị hủy. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-render-shared-worker-znotification.610ae4a8fd188a79f0ec.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-6"></a>`@2267` | Ghi nhật ký giữa các tiến trình | — | — | — | Gói đăng ký bộ thu nhật ký và xuất cấu hình thời gian ghi theo tiến trình. Không có đối chiếu nghiệp vụ UI tại đoạn này. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-render-shared-worker.adf2df48f327b7ec6a06.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-7"></a>`@8146` | Kho dữ liệu · thêm chỉ mục và cột | [archive.go:171](../archive.go#L171) `migrateArchiveSchema`, [archive.go:212](../archive.go#L212) `migrateArchiveSchema` | — | — | Bộ xử lý nhận thao tác tạo chỉ mục theo bảng và phân vùng, sau đó có nhánh thêm cột. Go nâng cấp bảng history bằng SQL. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-render.c5276233a109f1b3173a.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-8"></a>`@502` | Khởi động · tra người dùng gần nhất | — | — | — | Đoạn khởi tạo đọc khóa mới trước rồi dùng khóa cũ trong localStorage khi thiếu. Chưa xác định cơ chế chuyển khóa tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup-shared-worker-znotification.ddc69d659fe7615915db.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-9"></a>`@655` | Khay hệ thống và sự kiện thông báo | [desktop.go:1308](../desktop.go#L1308) `desktopManager.showFromTray`, [desktop.go:1826](../desktop.go#L1826) `desktopManager.handleNotificationClick` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Gói định nghĩa hai sự kiện riêng cho mở từ khay và bấm thông báo. Go có hai hàm xử lý riêng. Đoạn JS này chỉ khai báo sự kiện. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup-shared-worker.c73657f2801b1e81ccbd.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-10"></a>`@4189` | Nâng cấp kho · sao chép theo lô và xác minh | [archive.go:171](../archive.go#L171) `migrateArchiveSchema` | — | — | PC tiếp tục sao chép từ mốc đã ghi và kiểm tra số hàng trước khi đánh dấu bảng cũ. Go nâng cấp bảng tại chỗ. |

## `study/pc-26.12.20/pc-dist/lazy/default-login-startup-main-startup.0252309368268807332f.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-11"></a>`@9319` | Kiểm tra lỗi cơ sở dữ liệu định kỳ | — | — | — | PC thực hiện kiểm tra khi khởi động và đặt chu kỳ 20 phút, xóa bộ hẹn giờ cũ trước khi đặt lại. Chưa thấy lịch kiểm tra tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/lazy/default-main-startup-shared-worker.b92a6126ce45751e144a.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-12"></a>`@16343` | Trình ảnh · truy vấn từ mốc tin đang chọn | [photo_viewer.go:1315](../photo_viewer.go#L1315) `photoViewer.maybeLoadMore`, [photo_viewer.go:1703](../photo_viewer.go#L1703) `photoViewer.neighborEntries`, [photo_neighbors.go:35](../photo_neighbors.go#L35) `readPhotoNeighbors`, [photo_neighbors.go:91](../photo_neighbors.go#L91) `photoViewer.startNeighbors` | — | [photo_neighbors_test.go:63](../photo_neighbors_test.go#L63) `TestPhotoOldAnchorStillHasBothNeighborsAfterSwitchingThreads`, [photo_neighbors_test.go:92](../photo_neighbors_test.go#L92) `TestPhotoOldAnchorUsesLivePageAndNeverDuplicatesCurrent` | Nhánh kho mới tra mã hội thoại và mã tin để lấy thời gian gửi cùng mã tin phía máy khách. Go giữ mốc theo hội thoại gốc sau khi chuyển chat, quét tối đa 16 trang để tìm 20 ảnh mỗi phía. |

## `study/pc-26.12.20/pc-dist/lazy/lang-en.8cf352d5273d25edd86d.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-13"></a>`@287126` | Bản dịch tiếng Anh · thử lại | — | — | — | Danh mục tiếng Anh tách nhãn thử lại, hướng dẫn bấm và thông báo chờ. Không suy ra hành vi bấm nút từ bảng dịch. |

## `study/pc-26.12.20/pc-dist/lazy/lang-vi.ec5bc9d0e1fba3fd39ad.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-14"></a>`@426843` | Bản dịch tiếng Việt · thử lại | [photo_viewer.go:3578](../photo_viewer.go#L3578) `photoViewerHover` | — | — | Nhãn Thử lại xuất hiện trong chú giải của trình ảnh Go. Đây là đối chiếu văn bản, chưa xác định màn hình PC nào dùng khóa này. |

## `study/pc-26.12.20/pc-dist/lazy/login-startup.eb134248b65e8df8e93f.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-15"></a>`@45443` | Đăng nhập QR · chờ xác nhận trên điện thoại | [login.go:265](../login.go#L265) `qrLoginController.NotifyScanned`, [login.go:430](../login.go#L430) `qrLoginController.run` | — | [login_shortcuts_p6c_test.go:55](../login_shortcuts_p6c_test.go#L55) `TestLoginP6COnScannedAndPreLoginAvatarDownload` | Màn hình hiển thị tên người đã quét và dòng chờ xác nhận. Go chuyển giao diện sang trạng thái chờ sau khi quét. |

## `study/pc-26.12.20/pc-dist/lazy/main-startup.46483c35d71ca7a89063.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="continuity-8"></a>`@614908` | Đã xem · lỗi sau khi xóa dấu chưa đọc | [outbound_activity.go:566](../outbound_activity.go#L566) `network.consumeReceiptResult`, [seen_retry.go:263](../seen_retry.go#L263) `network.seenRetryDeadline` | — | [seen_retry_test.go:14](../seen_retry_test.go#L14) `TestSeenFailureRecoversAfterSwitchAndRestart`, [seen_retry_guard_test.go:189](../seen_retry_guard_test.go#L189) `TestSeenRetryBackoffDoesNotBlockOtherChats` | Đường xử lý lỗi của sendClearUnreadToServer đưa việc gửi lại vào SEND_SEEN_V2. Lịch chờ của chat lỗi không cản việc xác nhận chat đang mở. |
| <a id="sync-144"></a>`@643401` | Ghim hội thoại · khôi phục từ máy | [login.go:659](../login.go#L659) `runLive`, [conversation_pins.go:19](../conversation_pins.go#L19) `cachedPinOrder` | — | [conversation_pins_test.go:48](../conversation_pins_test.go#L48) `TestConversationPinCachePersistsServerOrderAcrossRestart` | JS khôi phục ưu tiên từ kho theo tài khoản. Go lưu thứ tự có sẵn, bản cũ chỉ có cờ. |
| <a id="sync-145"></a>`@645292` | Ghim hội thoại · ưu tiên | [internal/inbox/pins.go:52](../internal/inbox/pins.go#L52) `Store.PinnedIDs`, [internal/inbox/inbox.go:2341](../internal/inbox/inbox.go#L2341) `Store.Snapshot` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | Go giữ thứ tự vị trí tương ứng thay cho mốc thời gian tuyệt đối. |
| <a id="sync-146"></a>`@645940` | Ghim hội thoại · phân tab | [actions.go:3262](../actions.go#L3262) `pinConversation`, [sync.go:2876](../sync.go#L2876) `perform` | [service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [conversation_pins_test.go:83](../conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` | Bản gốc tách Ưu tiên và Khác khi gửi và kiểm tra giới hạn ghim theo tab. |
| <a id="sync-147"></a>`@646624` | Bỏ ghim hội thoại · phân tab | [actions.go:3262](../actions.go#L3262) `pinConversation`, [sync.go:2876](../sync.go#L2876) `perform` | [service_conv.go:203](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L203) `ConvService.UpdatePinnedInTab` | [conversation_pins_test.go:83](../conversation_pins_test.go#L83) `TestConversationPinUsesTargetTabAndWireID` | Gửi actionType 2 và tab đích khi bỏ ghim. |
| <a id="sync-148"></a>`@648947` | Ghim hội thoại · áp dụng thay đổi | [sync.go:2351](../sync.go#L2351) `network.handleFinished`, [internal/inbox/pins.go:11](../internal/inbox/pins.go#L11) `Store.Pin` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | Ghim mới lên đầu, bỏ ghim trả hội thoại về vị trí theo tin gần nhất. |
| <a id="sync-149"></a>`@650848` | Ghim hội thoại · hai danh sách của máy chủ | [conversation_pins.go:60](../conversation_pins.go#L60) `decodeConversationPins`, [conversation_pins.go:91](../conversation_pins.go#L91) `network.loadPinned` | [service_conv.go:162](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L162) `ConvService.ListPinned` | [conversation_pins_test.go:16](../conversation_pins_test.go#L16) `TestConversationPinsServerListReplacesBothTabs` | Ghép conversations và otherTabConvs, bỏ ô media đặc biệt và chống trùng. |
| <a id="sync-150"></a>`@652357` | Ghim hội thoại · đổi thứ tự | [internal/inbox/pins.go:64](../internal/inbox/pins.go#L64) `Store.ReplacePins` | — | [internal/inbox/pins_test.go:29](../internal/inbox/pins_test.go#L29) `TestConversationPinPriorityIndependentOfMessageTime` | So sánh thứ tự trước khi cập nhật để tránh vẽ lại khi danh sách không đổi. |
| <a id="sync-151"></a>`@652663` | Ghim hội thoại · đối soát | [internal/inbox/pins.go:64](../internal/inbox/pins.go#L64) `Store.ReplacePins` | [service_conv.go:162](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L162) `ConvService.ListPinned` | [internal/inbox/pins_test.go:57](../internal/inbox/pins_test.go#L57) `TestConversationPinSnapshotPreservesConcurrentEditsAndDepartures` | Bỏ ghim đã biến mất khỏi danh sách hợp lệ, không khôi phục mục đã rời hoặc xóa. |
| <a id="sync-152"></a>`@653286` | Ghim hội thoại · thứ tự phản hồi | [internal/inbox/pins.go:64](../internal/inbox/pins.go#L64) `Store.ReplacePins` | — | [conversation_pins_test.go:16](../conversation_pins_test.go#L16) `TestConversationPinsServerListReplacesBothTabs` | Bản gốc giảm dần ưu tiên từ phần tử đầu. Go giữ nguyên thứ tự hợp lệ. |
| <a id="sync-153"></a>`@654175` | Ghim hội thoại · lưu theo tài khoản | [autosave.go:152](../autosave.go#L152) `network.preferences`, [conversation_pins.go:33](../conversation_pins.go#L33) `network.conversationPins`, [archive.go:1410](../archive.go#L1410) `accountPrefs` | — | [conversation_pins_test.go:48](../conversation_pins_test.go#L48) `TestConversationPinCachePersistsServerOrderAcrossRestart` | Lưu các mã ghim đang có theo đúng thứ tự và xóa cờ đã gỡ khỏi bộ nhớ máy. |
| <a id="sync-14"></a>`@726904` | V1 · đếm số lần tải lại | [transfer_retry.go:30](../transfer_retry.go#L30) `retryMobileDownload`, [transfer_retry.go:50](../transfer_retry.go#L50) `PhoneTransferManager.downloadPhonePackage` | [service_cloud.go:507](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L507) `CloudService.PullMobileMsg` | [transfer_retry_test.go:36](../transfer_retry_test.go#L36) `TestV1PackageRetryMatchesDownloadPhase` | Bộ đếm thử lại thuộc pha tải, không đặt lại bằng trạng thái chờ. |
| <a id="sync-15"></a>`@733113` | V1 · lỗi tải gói | [transfer_retry.go:50](../transfer_retry.go#L50) `PhoneTransferManager.downloadPhonePackage`, [transfer_ui.go:42](../transfer_ui.go#L42) `transferActivityText` | — | [transfer_retry_test.go:36](../transfer_retry_test.go#L36) `TestV1PackageRetryMatchesDownloadPhase`, [transfer_retry_test.go:62](../transfer_retry_test.go#L62) `TestV1PackageRetryStopsOnCancelOrTerminalError` | Hai lần thử lại, cách nhau 5 giây với lỗi thuộc nhóm cho phép. |
| <a id="sync-16"></a>`@762061` | V1 · thông tin gói | [transfer_v1_import.go:33](../transfer_v1_import.go#L33) `parseV1BackupInfo`, [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent` | — | [transfer_v1_import_test.go:183](../transfer_v1_import_test.go#L183) `TestV1ProgressStagesAndPrivacy` | Đọc db_info. origin_db làm mốc hiển thị, backup_db dùng đối soát gói. |
| <a id="sync-17"></a>`@780130` | V1 · giao tác vụ mở gói | [transfer_v1_reader.go:197](../transfer_v1_reader.go#L197) `v1Process.unpack`, [transfer_v1_import.go:164](../transfer_v1_import.go#L164) `PhoneTransferManager.importV1Package` | — | [transfer_v1_reader_test.go:50](../transfer_v1_reader_test.go#L50) `TestV1AdapterContract` | Chọn định dạng đầu vào theo thông tin điện thoại. Chỉ có kiểm thử giao diện bộ đọc. |
| <a id="sync-18"></a>`@781144` | V1 · thứ tự khôi phục | [transfer_v1_import.go:164](../transfer_v1_import.go#L164) `PhoneTransferManager.importV1Package`, [transfer_v1_import.go:268](../transfer_v1_import.go#L268) `PhoneTransferManager.streamV1Rows`, [transfer_completion.go:49](../transfer_completion.go#L49) `network.refreshPhoneHistory` | — | [transfer_v1_import_test.go:79](../transfer_v1_import_test.go#L79) `TestV1ManagerDatabaseFlow` | Dựng danh sách hội thoại trước, sau đó nhập tin và làm mới phiên chat. |
| <a id="sync-19"></a>`@782557` | V1 · phân biệt mã người dùng | [transfer_v1_identity.go:118](../transfer_v1_identity.go#L118) `PhoneTransferManager.v1IdentityMapper`, [transfer_v1_identity.go:272](../transfer_v1_identity.go#L272) `v1IdentityTable.mapBatch` | [service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs` | [transfer_v1_identity_test.go:114](../transfer_v1_identity_test.go#L114) `TestV1MapIdentityFailClosed` | Không suy UID điện thoại từ mã phiên đăng nhập PC. |
| <a id="sync-20"></a>`@786553` | V1 · hủy khi phiên hết hiệu lực | [phone_transfer.go:3885](../phone_transfer.go#L3885) `PhoneTransferManager.recoverSavedTransfer`, [transfer_recovery.go:194](../transfer_recovery.go#L194) `PhoneTransferManager.disposeOldTransfer` | [service_cloud.go:521](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L521) `CloudService.CancelPullMobileMsg` | [phone_transfer_test.go:1112](../phone_transfer_test.go#L1112) `TestPhoneTransferMidTransferCancelAndCleanup` | Dọn phiên gián đoạn, không dùng kết quả cũ làm lệnh mới. |
| <a id="sync-21"></a>`@789521` | V1 · ánh xạ hai danh sách | [transfer_v1_identity.go:66](../transfer_v1_identity.go#L66) `v1IdentityTable.resolve` | [service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs` | [transfer_v1_identity_test.go:218](../transfer_v1_identity_test.go#L218) `TestV1IdentityLargeIDsAndTypedContactParamsOnly` | Tách nhóm với người dùng dù trùng phần số. |
| <a id="sync-22"></a>`@790430` | V1 · từ chối kết quả thiếu mã | [transfer_v1_identity.go:66](../transfer_v1_identity.go#L66) `v1IdentityTable.resolve` | [service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs` | [transfer_v1_identity_test.go:114](../transfer_v1_identity_test.go#L114) `TestV1MapIdentityFailClosed` | Độ dài mảng trả về phải khớp từng loại ID. |
| <a id="refresh-6"></a>`@890448` | Đồng bộ · tra nhóm theo mã toàn cục | [transfer_identity.go:260](../transfer_identity.go#L260) `zaloTransferAPI.ResolveGlobalGroupIDs`, [phone_transfer.go:5104](../phone_transfer.go#L5104) `PhoneTransferManager.resolveSync2GlobalIDs` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4`, [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [transfer_group_binding_test.go:12](../transfer_group_binding_test.go#L12) `TestLegacyGroupBindingRequiresConsistentDirectory`, [transfer_v2_groups_test.go:115](../transfer_v2_groups_test.go#L115) `TestV2MessageGroupIDsNeverFallThroughToUserOrRawNumber` | Tra mã nhóm theo dữ liệu nhóm. Không dùng kết quả tra người dùng cho nhóm có cùng mã. |
| <a id="media-117"></a>`@1074480` | Điều kiện giữ ảnh gốc khi chuyển tiếp | [attachment.go:293](../attachment.go#L293) `sendAttachment` | [service_file.go:171](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L171) `FileService.UploadPhotoOriginal` | [forward_wire_test.go:176](../forward_wire_test.go#L176) `TestForwardAttachmentFields` | JS kiểm cờ tải ảnh gốc và quyền tải lại. Go có đường gửi HD, cần đối chiếu điều kiện khi chuyển tiếp. |
| <a id="controls-27"></a>`@1243678` | Banner chat · xếp chồng thông báo trên danh sách tin | [timeline.go:3784](../timeline.go#L3784) `drawChatBannerStack`, [read_view.go:46](../read_view.go#L46) `presentedChatTop` | — | [read_occlusion_test.go:136](../read_occlusion_test.go#L136) `TestReadOcclusionAlbumTilesSDL`, [read_occlusion_test.go:262](../read_occlusion_test.go#L262) `TestReadOcclusionUsesPaintedHeightAndNetworkClip` | Cấu hình tối đa hai banner. Dùng chiều cao vùng đã vẽ trong từng cửa sổ khi xét ô ảnh nằm ở mép trên. |
| <a id="controls-28"></a>`@1274806` | Cửa sổ chat · không gửi đã xem từ khung hình cũ | [read_view.go:142](../read_view.go#L142) `network.focusedSeenView`, [read_view.go:147](../read_view.go#L147) `chatReadView.visibleSeen` | — | [read_occlusion_test.go:200](../read_occlusion_test.go#L200) `TestReadOcclusionPopoutResizeSDL` | Chờ cập nhật vùng nhìn sau khi đổi kích thước. Bộ thử giả lập chuyển tiêu điểm và kiểm tra yêu cầu xác nhận. |
| <a id="media-116"></a>`@1402256` | Kiểm tra hết hạn và cho bấm thử lại ảnh | [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Thành phần lỗi mặc định hỏi tính khả dụng của ảnh trước khi cho thử lại. |
| <a id="renderer-16"></a>`@2523046` | Duyệt tệp trước khi gửi · hộp chọn tệp | [file_batch.go:65](../file_batch.go#L65) `selectAttachments`, [file_batch.go:503](../file_batch.go#L503) `stageAttachmentsInComposer` | — | [media_library_test.go:640](../media_library_test.go#L640) `TestFileBatchQueueReorderCaptionToggleAndRetry` | PC mở hộp chọn theo chế độ nhiều tệp, nhớ thư mục tải lên và phân biệt thông báo trùng với vượt giới hạn. Go có bước chọn rồi đưa vào ô soạn. |
| <a id="sync-23"></a>`@2761717` | V2 · phân loại sự kiện | [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent`, [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [transfer_batch_test.go:9](../transfer_batch_test.go#L9) `TestV2FlexibleBatchAndInvalidControlDiagnostics` | transfer_status không tương đương upload_batch. |
| <a id="cycle31b-17"></a>`@2762060` | Đồng bộ V2 · xác thực mã phiên của thông báo điện thoại | [phone_transfer.go:3389](../phone_transfer.go#L3389) `PhoneTransferManager.matchesV2ControlLocked`, [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent`, [transfer_batch.go:56](../transfer_batch.go#L56) `PhoneTransferManager.matchesV2TargetLocked` | [client_events.go:1112](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1112) `Client.dispatchControlItem` | [transfer_control_session_test.go:10](../transfer_control_session_test.go#L10) `TestV2UnboundMobileSignalsCannotCancelOrConfirmNextRequest`, [transfer_control_session_test.go:50](../transfer_control_session_test.go#L50) `TestV2NativeControlsCannotUseLegacySessionFallback` | Không dùng mã phiên ngầm cho thông báo điện thoại kiểu V2 thiếu syncId. Kiểm tra cả cảnh báo, xác nhận, hủy và gói mới của phiên khác. |
| <a id="sync-24"></a>`@2762814` | V2 · từ chối và máy bận | [phone_transfer.go:3070](../phone_transfer.go#L3070) `isSyncFromMobileDevice`, [transfer_receive.go:448](../transfer_receive.go#L448) `mobileTransferError` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [sync_v1_controls_test.go:147](../sync_v1_controls_test.go#L147) `TestV2ControlsIgnoreUnrelatedAndInactiveRuns` | Bỏ sự kiện không thuộc thiết bị di động hoặc phiên hiện tại. |
| <a id="sync-25"></a>`@2763359` | V2 · lỗi nhận gói | [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch`, [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [transfer_wait_test.go:498](../transfer_wait_test.go#L498) `TestV2TransferErrorSupportsStringCodes` | Kiểm tra mã lỗi của gói và nhánh transfer_error. |
| <a id="continuity-21"></a>`@2782015` | V2 · xử lý phần còn dở khi kết nối lại | [transfer_recovery.go:153](../transfer_recovery.go#L153) `network.retryConnectedTransferCleanup`, [transfer_recovery.go:77](../transfer_recovery.go#L77) `PhoneTransferManager.claimRecovery` | — | [phone_transfer_restart_ack_test.go:186](../phone_transfer_restart_ack_test.go#L186) `TestV2ConnectedRetriesOnlyUnfinishedDisposal`, [phone_transfer_restart_ack_test.go:239](../phone_transfer_restart_ack_test.go#L239) `TestV2ConnectedWhileInitialCleanupIsOffline` | PC kiểm tra phiên cũ khi socket kết nối lại và bộ xử lý đang rảnh. Không tự bắt đầu lần đồng bộ mới hoặc suy đoán tiến độ điện thoại. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-login-main-startup-shared-worker-znotification.9aeecb49ee7424a9edee.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-17"></a>`@139` | Thư viện · sao chép thuộc tính đối tượng | — | — | — | Hàm hỗ trợ JavaScript duyệt khóa chuỗi và khóa Symbol có thể liệt kê. Không có chức năng giao diện độc lập. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-login-main-startup-shared-worker.341c4dee496e7f024e1b.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-18"></a>`@18227` | Thư viện · chế độ tô màu cú pháp | — | — | — | Đăng ký kiểu MIME JavaScript và ECMAScript cho trình soạn mã. Đoạn cấu hình chưa cho thấy màn hình sử dụng. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-login-render-shared-worker-znotification.88117ba2517e66e2d722.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-19"></a>`@127` | Thư viện · bộ hẹn giờ tương thích trình duyệt | — | — | — | Mã tương thích kiểm tra hàm hẹn giờ và hàm hủy hẹn giờ của môi trường chạy. Không có API nghiệp vụ tại đây. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-login-render-shared-worker.49f86da6f95e19dfd10d.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-20"></a>`@716` | Thư viện · chuyển trang sang trạng thái ẩn | — | — | — | Nhánh gọi một lần khi trang bị ẩn hoặc khi trình duyệt rảnh, rồi tháo bộ lắng nghe. Không suy ra hành vi thu nhỏ cửa sổ SDL từ đây. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-login-startup-main-startup-shared-worker.33ae9210e8938a832771.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-21"></a>`@14167` | Thư viện · xử lý Promise tự tham chiếu | — | — | — | Hàm hỗ trợ Promise từ chối việc lấy chính Promise làm kết quả. Không có màn hình tương ứng. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-main-startup-shared-worker.23b666b3d1344d0500c9.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-22"></a>`@54` | Thư viện · cắt một đoạn mảng | — | — | — | Hàm tính chỉ mục đầu và cuối với cả giá trị âm rồi chép mảng con. Không xác định được nghiệp vụ từ riêng tiện ích này. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-main-startup.c2a7cc2a9853fab36fb2.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-23"></a>`@13973` | Thư viện · phép lấy phần tử của tensor | — | — | — | Mô tả đầu vào và tham số của toán tử GatherV2. Đoạn này chưa xác định mô hình hoặc tính năng gọi toán tử. |

## `study/pc-26.12.20/pc-dist/lazy/vendors-shared-worker.f311df8028ec5e36b24b.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-24"></a>`@196` | Thư viện · nén Zstandard | [sync_v2_proto.go:251](../sync_v2_proto.go#L251) `DecompressSyncV2Zstd` | — | [sync_v2_zproto_test.go:178](../sync_v2_zproto_test.go#L178) `TestSyncChunkProtoZstdFramingRoundTrip` | Gói xuất giao diện Zstandard dạng đơn và dạng luồng. Go giải nén khung đồng bộ bằng thư viện Go. Điểm này chỉ đối chiếu định dạng. |

## `study/pc-26.12.20/pc-dist/lazy/zinp-playground.2ee3d128af6ce48f4218.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-25"></a>`@2998` | Khu thử nghiệm trình soạn thảo | — | — | — | Khu thử nghiệm kiểm tra trạng thái còn hoạt động và cho phép sửa của editor. Không dùng làm căn cứ cho thao tác trên ô soạn chat thật. |

## `study/pc-26.12.20/pc-dist/login.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-29"></a>`@4899` | Khởi động cửa sổ đăng nhập | — | — | — | Trình nạp chờ các gói dùng chung và gói đăng nhập trước khi chạy điểm vào. Go dùng cửa sổ SDL và không dùng cơ chế nạp gói web. |

## `study/pc-26.12.20/pc-dist/mainless-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-30"></a>`@746065` | Tạo ảnh thu nhỏ · tỷ lệ và góc xoay | — | — | — | Trong nhánh có cờ thu nhỏ, chiều rộng trên 800 px được đưa về 600 px theo tỷ lệ và đổi trục khi xoay 90 độ. Chưa thấy cùng quy tắc trong Go. Không dùng ngưỡng này để suy ra chất lượng ảnh nhận. |

## `study/pc-26.12.20/pc-dist/opfs-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-31"></a>`@109436` | Nhật ký web · đọc một khoảng của tệp | — | — | — | Worker đọc theo vị trí vào vùng đệm có độ dài bằng hiệu hai mốc, trả lỗi khi tệp rỗng. Đây là đường đọc nhật ký web. |

## `study/pc-26.12.20/pc-dist/pdf-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-32"></a>`@4679` | Thư viện PDF · tiếp nhận tài liệu | — | — | — | Worker PDF nhận yêu cầu tài liệu và tạo bộ xử lý cho từng tài liệu. Chưa xác định bộ đọc PDF tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/preview-thumb-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-33"></a>`@120485` | Ảnh chờ · tạo bản xem nhỏ trên worker | [photo_embedded.go:99](../photo_embedded.go#L99) `decodeEmbeddedPhoto`, [photo_placeholder.go:32](../photo_placeholder.go#L32) `pendingPhotoPlaceholder` | — | [photo_placeholder_test.go:18](../photo_placeholder_test.go#L18) `TestPhotoInlineEnvelopeAndAlbum` | PC tạo bản xem tạm trong khung 24 × 24 px trên nền trắng rồi lấy dữ liệu ảnh. Go giải mã ảnh nhúng ở phía nhận để hiện trong lúc chờ ảnh chính. |

## `study/pc-26.12.20/pc-dist/render.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-34"></a>`@5997` | Khởi động cửa sổ chính | — | — | — | Trình nạp chờ một nhóm gói dùng chung cùng gói khởi động chính trước khi chạy điểm vào. Không có bộ nạp Webpack tương ứng trong Go. |

## `study/pc-26.12.20/pc-dist/search-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-35"></a>`@263867` | Tìm kiếm · phân biệt tổ hợp bộ lọc | [all_search.go:1688](../all_search.go#L1688) `globalSearchState.filterSig`, [all_search.go:2215](../all_search.go#L2215) `globalSearchState.cycleMsgConvFilter` | — | [search_history_regression_test.go:64](../search_history_regression_test.go#L64) `TestSearchTabsAvoidUnrelatedArchiveScans` | Worker sắp tên các bộ lọc để phân biệt theo hội thoại, loại tin hoặc cả hai. Go tạo khóa từ thẻ, hội thoại, ngày và đuôi tệp. Chưa xác nhận cùng quy tắc ưu tiên tác vụ. |

## `study/pc-26.12.20/pc-dist/shared-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="receipts-5"></a>`@43417` | V2 · phân biệt bảng mã protobuf và mã giao diện | [sync_v2_proto.go:1276](../sync_v2_proto.go#L1276) `sync2DeliveryStatus` | — | [read_status_sources_test.go:32](../read_status_sources_test.go#L32) `TestReadStatusV1V2ImportCannotProvePeerSeen` | Mã 4 trên đường truyền không tương đương MSG_SEEN phía PC. Bộ chuyển đổi của worker xử lý riêng tin của mình. |
| <a id="receipts-7"></a>`@67980` | V1 · xác định người gửi khi nhập lịch sử | [transfer_v1_rows.go:530](../transfer_v1_rows.go#L530) `v1Row.entry` | — | [read_status_sources_test.go:32](../read_status_sources_test.go#L32) `TestReadStatusV1V2ImportCannotProvePeerSeen` | Cờ trên tin đến phản ánh đọc cục bộ. Tin tự gửi đi qua nhánh MSG_DELIVERED. |
| <a id="media-118"></a>`@71435` | Lọc tin cần tải tự động sau đồng bộ | [transfer_completion.go:40](../transfer_completion.go#L40) `network.refreshTransferredHistory`, [image_prefetch.go:135](../image_prefetch.go#L135) `avatarCache.tickImagePrefetch` | — | — | Worker dùng hạn theo ngày và loại trừ sticker AI. Chưa thấy cùng bộ lọc sau đồng bộ ở Go. |
| <a id="sync-26"></a>`@77743` | V1 · bảng chat chung | [transfer_v1_rows.go:330](../transfer_v1_rows.go#L330) `v1ChatQuery`, [transfer_v1_rows.go:342](../transfer_v1_rows.go#L342) `v1Row.scanChat` | — | [transfer_v1_rows_test.go:40](../transfer_v1_rows_test.go#L40) `TestV1RowsLegacyOwnerAndReadOnly` | Đọc bản ghi theo chủ hội thoại của định dạng 0. |
| <a id="receipts-8"></a>`@87812` | V1 · chuyển đổi định dạng lịch sử thứ hai | [transfer_v1_rows.go:530](../transfer_v1_rows.go#L530) `v1Row.entry` | — | [read_status_sources_test.go:32](../read_status_sources_test.go#L32) `TestReadStatusV1V2ImportCannotProvePeerSeen` | Nhánh còn lại cũng chuẩn hóa theo người gửi. Không suy ra đã xem từ việc sao lưu thành công. |
| <a id="renderer-42"></a>`@87957` | Đồng bộ V1 · tách trích dẫn khỏi tin trả lời | [transfer_v1_rows.go:530](../transfer_v1_rows.go#L530) `v1Row.entry`, [transfer_v1_rows.go:564](../transfer_v1_rows.go#L564) `v1Row.entry` | — | [transfer_v1_quote_expiry_test.go:14](../transfer_v1_quote_expiry_test.go#L14) `TestV1QuoteExpiryArchive` | Worker lấy trích dẫn từ dữ liệu đính kèm và TTL của tin trả lời từ bản ghi hội thoại. Go kiểm tra thời hạn trong trích dẫn gốc trước khi tạo bản xem trước và giữ lại nội dung của tin trả lời. |
| <a id="sync-27"></a>`@97419` | V1 · bản ghi lỗi | [transfer_v1_reader.go:227](../transfer_v1_reader.go#L227) `v1Process.parse`, [transfer_v1_rows.go:475](../transfer_v1_rows.go#L475) `emitV1Rows` | — | [transfer_v1_rows_test.go:323](../transfer_v1_rows_test.go#L323) `TestV1RowsExplicitBinNetFailureKeepsSlot` | Giữ vị trí khi một bản ghi BinNet lỗi để không xô các tin sau. |
| <a id="sync-28"></a>`@98254` | V1 · tệp theo hội thoại | [transfer_v1_rows.go:42](../transfer_v1_rows.go#L42) `v1Owner`, [transfer_v1_rows.go:57](../transfer_v1_rows.go#L57) `v1Databases` | — | [transfer_v1_rows_test.go:96](../transfer_v1_rows_test.go#L96) `TestV1RowsPerConversationAndBinNet` | Nhận diện tệp riêng cho cá nhân và nhóm. |
| <a id="sync-29"></a>`@99334` | V1 · lọc tin được nhập | [transfer_v1_rows.go:369](../transfer_v1_rows.go#L369) `v1ContentQuery`, [transfer_v1_rows.go:378](../transfer_v1_rows.go#L378) `v1Row.scanContent` | — | [transfer_v1_rows_test.go:96](../transfer_v1_rows_test.go#L96) `TestV1RowsPerConversationAndBinNet` | Kiểm tra trạng thái, mã phía máy khách và loại tin bị loại. |
| <a id="sync-30"></a>`@99953` | V1 · hội thoại định dạng 1 | [transfer_v1_rows.go:286](../transfer_v1_rows.go#L286) `inspectV1Owners`, [transfer_v1_rows.go:394](../transfer_v1_rows.go#L394) `readV1Rows` | — | [transfer_v1_rows_test.go:96](../transfer_v1_rows_test.go#L96) `TestV1RowsPerConversationAndBinNet` | Đọc hội thoại từ bộ cơ sở dữ liệu tách tệp. |
| <a id="sync-31"></a>`@100235` | V1 · ánh xạ thành viên | [transfer_v1_identity.go:118](../transfer_v1_identity.go#L118) `PhoneTransferManager.v1IdentityMapper`, [transfer_v1_identity.go:272](../transfer_v1_identity.go#L272) `v1IdentityTable.mapBatch` | [service_mobile_ids.go:22](https://github.com/kami2k1/zalo-api/blob/main/service_mobile_ids.go#L22) `ProfileService.ResolveMobileIDs`, [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [transfer_v1_identity_test.go:21](../transfer_v1_identity_test.go#L21) `TestV1MapOwnersSendersAndArchive` | Đối chiếu thành viên khi chuyển mã người dùng sang mã PC. |
| <a id="sync-32"></a>`@104417` | V1 · chọn bộ đọc | [transfer_v1_reader.go:197](../transfer_v1_reader.go#L197) `v1Process.unpack`, [transfer_v1_host_windows.go:61](../transfer_v1_host_windows.go#L61) `installedV1Reader` | — | [transfer_v1_reader_test.go:18](../transfer_v1_reader_test.go#L18) `TestInstalledV1ReaderReadOnly`, [transfer_v1_reader_test.go:50](../transfer_v1_reader_test.go#L50) `TestV1AdapterContract` | Định dạng 0 nhận tệp, định dạng 1 nhận thư mục. |
| <a id="sync-33"></a>`@104913` | V1 · tiến độ khôi phục | [transfer_v1_import.go:164](../transfer_v1_import.go#L164) `PhoneTransferManager.importV1Package`, [transfer_ui.go:13](../transfer_ui.go#L13) `transferBarPercent`, [transfer_ui.go:42](../transfer_ui.go#L42) `transferActivityText` | — | [transfer_v1_import_test.go:183](../transfer_v1_import_test.go#L183) `TestV1ProgressStagesAndPrivacy` | Worker báo tiến độ theo hội thoại. |
| <a id="sync-125"></a>`@105235` | Chọn kho dữ liệu khi đổi tài khoản | [archive.go:233](../archive.go#L233) `archiveIdentity`, [archive.go:305](../archive.go#L305) `openArchiveContext` | — | [profile_migration_test.go:101](../profile_migration_test.go#L101) `TestProfileDistinctInstancesAndAliases` | Worker chọn bộ lưu theo tài khoản khi phiên thay đổi. Go tạo kho SQLite theo danh tính. |
| <a id="renderer-36"></a>`@174200` | Dọn dữ liệu cũ · xử lý tiến độ đã hoàn tất | — | — | — | Worker kiểm tra yêu cầu hủy và bỏ qua bước dọn đã hoàn tất. Chưa tìm thấy tác vụ di chuyển cấu trúc tài nguyên tương ứng trong Go. |
| <a id="sync-34"></a>`@284693` | V2 · tuổi phiên còn sót | [transfer_recovery.go:178](../transfer_recovery.go#L178) `staleV2Cleanup`, [transfer_recovery.go:194](../transfer_recovery.go#L194) `PhoneTransferManager.disposeOldTransfer` | [service_cloud.go:717](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L717) `CloudService.RequestSyncCommand` | [transfer_wait_test.go:570](../transfer_wait_test.go#L570) `TestV2CleanupAgeNeverExpiresCommittedACK` | Mốc dọn phiên là 24 giờ. Go giữ riêng xác nhận cho gói đã ghi. |
| <a id="continuity-22"></a>`@285736` | V2 · ghi kết quả đóng phiên sau khi có xác nhận | [phone_transfer.go:3746](../phone_transfer.go#L3746) `PhoneTransferManager.finishTransferACK`, [transfer_recovery.go:19](../transfer_recovery.go#L19) `TransferCheckpoint.needsCompletionACK` | — | [phone_transfer_restart_ack_test.go:296](../phone_transfer_restart_ack_test.go#L296) `TestV2PersistAcceptedACKWithoutResendingIt`, [phone_transfer_restart_ack_test.go:19](../phone_transfer_restart_ack_test.go#L19) `TestV2ExplicitCancellationNeverRecoversAsSuccessACK` | Giữ phiên chưa hoàn tất để xử lý sau. Khi đã nhận xác nhận thành công, Go chỉ thử ghi lại trên máy. Nếu ổ liên tục từ chối ghi, lần mở sau vẫn có thể thấy trạng thái cũ. |
| <a id="sync-35"></a>`@285988` | V2 · thử dọn lại khi mở app | [transfer_recovery.go:194](../transfer_recovery.go#L194) `PhoneTransferManager.disposeOldTransfer`, [transfer_rpc.go:39](../transfer_rpc.go#L39) `PhoneTransferManager.disposeV2` | [service_cloud.go:717](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L717) `CloudService.RequestSyncCommand` | [transfer_wait_test.go:65](../transfer_wait_test.go#L65) `TestRecoverOrphanedActiveV2SessionDisposesAndShowsRetry`, [transfer_wait_test.go:617](../transfer_wait_test.go#L617) `TestV2FailedDisposalPreservesOriginalResult` | Dọn thất bại vẫn giữ phiên cho lần thử sau. |
| <a id="sync-36"></a>`@289221` | V2 · chờ sau xác nhận | [transfer_receive.go:137](../transfer_receive.go#L137) `PhoneTransferManager.waitPolicy`, [transfer_receive.go:162](../transfer_receive.go#L162) `PhoneTransferManager.beginTransferWait`, [phone_transfer.go:3124](../phone_transfer.go#L3124) `PhoneTransferManager.HandleControlEvent` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [transfer_wait_test.go:48](../transfer_wait_test.go#L48) `TestV2BypassWithoutBatchHasBoundedWait`, [transfer_wait_test.go:339](../transfer_wait_test.go#L339) `TestTransferBypassConfirmationIsNotUploadProgress` | Cả mã 4 và 5 đều có thể đang chuẩn bị, chưa chứng minh đã tải được byte nào. |
| <a id="sync-37"></a>`@290381` | V2 · đóng phiên đến muộn | [transfer_recovery.go:189](../transfer_recovery.go#L189) `PhoneTransferManager.markDisposePendingLocked`, [transfer_rpc.go:52](../transfer_rpc.go#L52) `PhoneTransferManager.closeV2ForNext` | [service_cloud.go:717](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L717) `CloudService.RequestSyncCommand` | [sync_v2_zproto_test.go:644](../sync_v2_zproto_test.go#L644) `TestSyncV2FailedIntermediateACKStopsAndCanBeClosed` | Chỉ xóa trạng thái sau phản hồi dọn phiên thành công. |
| <a id="continuity-23"></a>`@290599` | V2 · giữ thông tin phiên trước khi yêu cầu điện thoại | [transfer_reprepare.go:232](../transfer_reprepare.go#L232) `PhoneTransferManager.runSyncV2Requests`, [transfer_reprepare.go:354](../transfer_reprepare.go#L354) `PhoneTransferManager.commitCompletedV2` | — | [phone_transfer_restart_ack_test.go:286](../phone_transfer_restart_ack_test.go#L286) `TestV2RequestNeedsDurableSessionBeforeContactingPhone`, [phone_transfer_restart_ack_test.go:159](../phone_transfer_restart_ack_test.go#L159) `TestV2ShutdownExactlyAfterDurableCommitPreservesACK` | Kết quả lưu cục bộ, ý định hủy và xác nhận máy chủ được theo dõi riêng. Go dừng trước yêu cầu mới nếu không lưu được phiên. |
| <a id="sync-38"></a>`@295162` | V2 · yêu cầu theo phân vùng | [phone_transfer.go:4982](../phone_transfer.go#L4982) `PhoneTransferManager.requestSyncV2Session`, [transfer_query.go:13](../transfer_query.go#L13) `syncV2Plan` | [service_cloud.go:717](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L717) `CloudService.RequestSyncCommand` | [transfer_query_test.go:10](../transfer_query_test.go#L10) `TestSyncV2RemotePreparationPlan`, [transfer_query_test.go:27](../transfer_query_test.go#L27) `TestSyncV2ZeroDaysNeverExpandsToFullHistory` | Mang mã phiên người dùng và khoảng thời gian của từng phân vùng. |
| <a id="sync-39"></a>`@296555` | V2 · lọc gói | [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch`, [phone_transfer.go:3389](../phone_transfer.go#L3389) `PhoneTransferManager.matchesV2ControlLocked`, [phone_transfer.go:5198](../phone_transfer.go#L5198) `PhoneTransferManager.receiveVerifyDecryptImportV2` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [transfer_batch_test.go:39](../transfer_batch_test.go#L39) `TestV2TypedBatchScopeAndSessionRouting`, [sync_v2_zproto_test.go:525](../sync_v2_zproto_test.go#L525) `TestSyncV2ChecksumlessDuplicateAndConflictDetection` | Đối chiếu phiên hiện tại, số gói và gói đã nhận. |
| <a id="cycle31b-15"></a>`@296584` | Đồng bộ V2 · bỏ qua thông báo về cùng một gói | [transfer_batch.go:19](../transfer_batch.go#L19) `v2NoticeIdentity`, [transfer_batch.go:32](../transfer_batch.go#L32) `PhoneTransferManager.rememberV2NoticeLocked`, [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch` | [client_events.go:1112](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1112) `Client.dispatchControlItem` | [transfer_batch_duplicate_test.go:16](../transfer_batch_duplicate_test.go#L16) `TestV2RepeatedNoticeCannotFillQueueOrRenewTimer`, [transfer_batch_duplicate_test.go:51](../transfer_batch_duplicate_test.go#L51) `TestV2RepeatedCommittedBatchDoesNotDownloadExpiredURL` | Đối chiếu kiểm tra trùng trước khi xếp hàng. Tách gói trùng khỏi gói xung đột, cho phép thử lại nếu tải lỗi. Không ghi URL tải hay thông tin riêng của gói vào nhật ký. |
| <a id="cycle31b-16"></a>`@297031` | Đồng bộ V2 · thử lại gói chưa hoàn tất | [transfer_batch.go:41](../transfer_batch.go#L41) `PhoneTransferManager.markV2DownloadedLocked`, [phone_transfer.go:3412](../phone_transfer.go#L3412) `PhoneTransferManager.pushChunkLocked` | — | [transfer_batch_duplicate_test.go:118](../transfer_batch_duplicate_test.go#L118) `TestV2RepeatedNoticeDiscardedOnlyAfterSuccessfulEnqueue`, [transfer_batch_duplicate_test.go:143](../transfer_batch_duplicate_test.go#L143) `TestV2RepeatedNoticeDoesNotBlockRetryAfterFirstDownloadFailure` | Khi hàng đợi chưa nhận gói hoặc lượt tải thất bại, cùng chỉ mục vẫn có thể được thử lại. |
| <a id="sync-40"></a>`@297290` | V2 · kiểm tra đủ phạm vi | [phone_transfer.go:5198](../phone_transfer.go#L5198) `PhoneTransferManager.receiveVerifyDecryptImportV2` | [service_cloud.go:717](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L717) `CloudService.RequestSyncCommand` | [sync_v2_zproto_test.go:640](../sync_v2_zproto_test.go#L640) `TestSyncV2IntermediateSessionNeverAdvertisesFinalACK`, [sync_v2_zproto_test.go:644](../sync_v2_zproto_test.go#L644) `TestSyncV2FailedIntermediateACKStopsAndCanBeClosed`, [transfer_integrity_test.go:137](../transfer_integrity_test.go#L137) `TestTransferInitialLastIndexPrecedesEarlierChunks` | Tách kết quả theo phạm vi, phiên trung gian chưa phải kết quả cuối. |
| <a id="refresh-3"></a>`@350728` | V2 · thời điểm tra lại mã còn thiếu | [transfer_v2_groups.go:60](../transfer_v2_groups.go#L60) `knownV2Groups`, [transfer_v2_groups.go:46](../transfer_v2_groups.go#L46) `awaitGroupDirectory` | — | [transfer_v2_groups_test.go:69](../transfer_v2_groups_test.go#L69) `TestV2ConversationGroupLookupOnlyRetriesGaps` | Các lần tra lại chờ 500, 1.500 rồi 3.000 mili giây. Có thể hủy trong lúc chờ. |
| <a id="continuity-20"></a>`@352339` | V2 · tránh nhập nhầm lịch sử có mã nhóm rút gọn | [transfer_repair.go:50](../transfer_repair.go#L50) `zaloTransferAPI.legacyPhoneBindings`, [transfer_v2_groups.go:60](../transfer_v2_groups.go#L60) `knownV2Groups` | — | [transfer_cycle2_groups_test.go:13](../transfer_cycle2_groups_test.go#L13) `TestCycle2LegacyGroupBindingRejectsLossyPrefixCollision`, [transfer_cycle2_groups_test.go:41](../transfer_cycle2_groups_test.go#L41) `TestCycle2LegacyUnresolvedGroupsStayPendingInArchive`, [transfer_group_alias_time_probe_test.go:331](../transfer_group_alias_time_probe_test.go#L331) `TestGroupAliasTimesOfflineCounts` | Yêu cầu mới dùng mã nhóm đầy đủ. Với dữ liệu của Go cũ, chỉ gắn lịch sử khi có kết quả duy nhất. Kiểm tra trùng mã giữa hai kho chỉ dùng để chẩn đoán. |
| <a id="refresh-2"></a>`@352339` | V2 · ghép mã nhóm trước khi yêu cầu tin | [transfer_v2_groups.go:60](../transfer_v2_groups.go#L60) `knownV2Groups`, [transfer_reprepare.go:326](../transfer_reprepare.go#L326) `PhoneTransferManager.runSyncV2Requests`, [transfer_identity.go:260](../transfer_identity.go#L260) `zaloTransferAPI.ResolveGlobalGroupIDs` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4`, [service_group.go:1162](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1162) `GroupService.GetMultiInfoV2` | [transfer_v2_groups_test.go:205](../transfer_v2_groups_test.go#L205) `TestV2ConversationFiltersUnknownGroupsButRequestsDirectAndCloud`, [transfer_v2_groups_test.go:260](../transfer_v2_groups_test.go#L260) `TestV2ConversationRefreshesStaleGroupDirectoryOnce` | PC lọc hội thoại chưa đổi được mã. Go đối chiếu danh sách nhóm trước khi yêu cầu tin và giữ lượt tải My Documents. Nếu danh sách cũ thiếu nhóm, Go làm mới tối đa một lần trong bước này. |
| <a id="refresh-5"></a>`@352446` | V2 · theo dõi hội thoại không xác định được trên PC | [transfer_v2_groups.go:148](../transfer_v2_groups.go#L148) `filterV2MessageGroups`, [phone_transfer.go:5267](../phone_transfer.go#L5267) `PhoneTransferManager.receiveVerifyDecryptImportV2`, [transfer_ui.go:264](../transfer_ui.go#L264) `addTransferCounters`, [transfer_trace.go:62](../transfer_trace.go#L62) `PhoneTransferManager.transferReport`, [transfer_rpc.go:69](../transfer_rpc.go#L69) `PhoneTransferManager.transferLabelLocked` | — | [transfer_v2_groups_test.go:17](../transfer_v2_groups_test.go#L17) `TestV2UnmatchedGroupRowsAreNotReportedAsFullSuccess`, [transfer_v2_groups_test.go:170](../transfer_v2_groups_test.go#L170) `TestV2PartialHistorySurvivesPresentationAndBanner` | JS loại hội thoại chưa xác định và ghi nhận số lượng. Go tách số nhóm chưa yêu cầu khỏi số tin đã nhận nhưng chưa ghép nhóm. Cảnh báo trong giao diện là phần bổ sung của Go. |
| <a id="refresh-4"></a>`@353075` | V2 · dừng khi không tra thêm được mã | [transfer_v2_groups.go:60](../transfer_v2_groups.go#L60) `knownV2Groups`, [transfer_identity.go:183](../transfer_identity.go#L183) `zaloTransferAPI.groupDirectorySince` | [service_group.go:1059](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1059) `GroupService.ListV4` | [transfer_v2_groups_test.go:91](../transfer_v2_groups_test.go#L91) `TestV2ConversationGroupLookupStopsOnStallCancelAndIncompleteDirectory`, [transfer_v2_groups_test.go:152](../transfer_v2_groups_test.go#L152) `TestV2OptionalGroupRetryCannotEraseAnEarlierMatch` | Dừng sau hai lần không tìm thêm được mã. Lỗi tra bổ sung không xóa kết quả đã xác định. Lỗi tải danh sách ban đầu làm dừng lượt nhập. |
| <a id="receipts-6"></a>`@373076` | V2 · trạng thái sau chuyển đổi tin từ điện thoại | [sync_v2_proto.go:1276](../sync_v2_proto.go#L1276) `sync2DeliveryStatus` | — | [read_status_sources_test.go:32](../read_status_sources_test.go#L32) `TestReadStatusV1V2ImportCannotProvePeerSeen`, [read_status_sources_test.go:63](../read_status_sources_test.go#L63) `TestReadStatusImportedMessageAdvancesOnlyAfterReceipt` | Worker chuẩn hóa tin của mình thành MSG_DELIVERED và tin đến thành MSG_READ. Go không nâng tin của mình thành đã xem khi thiếu xác nhận. |

## `study/pc-26.12.20/pc-dist/sqlite.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-37"></a>`@979` | Điểm vào SQLite rỗng | — | — | — | Mô-đun được điểm vào gọi có thân rỗng. Tệp này không cung cấp bằng chứng về câu lệnh SQL hay cách lưu tin. |

## `study/pc-26.12.20/pc-dist/sync-v2-sub-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-38"></a>`@404442` | Đồng bộ V2 · ghi tin, phương tiện, tệp và thời hạn | [phone_transfer.go:966](../phone_transfer.go#L966) `archiveTransferStore.ImportTransferBatch`, [transfer_import_rows.go:32](../transfer_import_rows.go#L32) `phoneImportRows.flush` | — | [phone_transfer_test.go:642](../phone_transfer_test.go#L642) `TestPhoneTransferV2HappyPath`, [phone_transfer_test.go:785](../phone_transfer_test.go#L785) `TestPhoneTransferV2HappyPath` | PC gom theo hội thoại, ghi từng lô rồi xử lý phương tiện, tệp và TTL từ các tin ghi thành công. Go ghi history và bỏ tin có TTL, Transient hoặc Expires ngay trong bước nhập. |
| <a id="renderer-39"></a>`@1076183` | Đồng bộ V2 · thời hạn riêng của nội dung trích dẫn | [sync_v2_proto.go:1149](../sync_v2_proto.go#L1149) `unmarshalSync2Quote`, [sync_v2_proto.go:1461](../sync_v2_proto.go#L1461) `Sync2MessageChunkToTransferEntries` | — | [sync_v2_quote_expiry_test.go:13](../sync_v2_quote_expiry_test.go#L13) `TestSyncV2QuoteExpiryArchive` | Hàm tạo lịch hết hạn tính riêng thời điểm của trích dẫn bằng mốc của trích dẫn cộng TTL. Kho Go chưa có lịch xóa từng trích dẫn, nên khi nhập V2 chỉ giữ trích dẫn có TTL bằng 0 hoặc không có TTL và giữ nguyên tin trả lời. |

## `study/pc-26.12.20/pc-dist/zd-worker.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-40"></a>`@9025566` | Ảnh · chuyển JPEG XL sang JPEG | [photo_source.go:11](../photo_source.go#L11) `photoCompatibilityURL`, [photo_viewer.go:961](../photo_viewer.go#L961) `decodeViewerImage` | — | [photo_session_test.go:15](../photo_session_test.go#L15) `TestPhotoCompatibilityKeepsSignedQueryAndScope` | Worker gọi trình giải mã JPEG XL, kiểm tra kết quả rồi sao chép dữ liệu JPEG. Go yêu cầu biến thể JPEG với đường dẫn đủ điều kiện. Hai đường xử lý khác nhau. |

## `study/pc-26.12.20/pc-dist/znotification.8d29812a9ec1789a3a18.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="renderer-41"></a>`@5027` | Thông báo · đóng cửa sổ mà không mở chat | [desktop.go:1807](../desktop.go#L1807) `desktopManager.queueNotificationClick`, [desktop.go:2070](../desktop.go#L2070) `execNotifyDriver.Close` | — | [desktop_test.go:532](../desktop_test.go#L532) `TestDesktopNotificationsClickAndZeroLeak` | Nút đóng xóa hẹn giờ, ẩn cửa sổ và chặn sự kiện bấm lan lên phần nội dung. Go tách thao tác đóng khỏi xử lý nhấp thông báo qua trình điều khiển hệ điều hành. |

## `study/renderer/compact-app-pc.pretty.js`

File gốc `upstream/pc-dist/compact-app-pc.f32c58b63b6f4273a8a4.js`.

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-88"></a>`123891` | Chủ nhóm · hộp xác nhận rời | [group_leave.go:260](../group_leave.go#L260) `beginGroupDeparture`, [group_leave.go:322](../group_leave.go#L322) `showGroupDeparture` | — | [group_leave_test.go:18](../group_leave_test.go#L18) `TestGroupLeaveFromPanelAndRestart`, [group_leave_test.go:173](../group_leave_test.go#L173) `TestDestructiveDialogsCancelSDL` | Hiện hướng dẫn chuyển quyền và tùy chọn rời im lặng. |
| <a id="sync-75"></a>`385783` | Lấy trạng thái tin đã gửi | [sync.go:2730](../sync.go#L2730) `network.queryMessageStatus`, [sync.go:2756](../sync.go#L2756) `perform`, [sync.go:2758](../sync.go#L2758) `perform` | [service_message.go:1103](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1103) `MessageService.GetStatus`, [service_group.go:976](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L976) `GroupService.GetStatus` | — | JS cho phép socket hoặc HTTP, truy vấn nhóm có danh sách thành viên. |
| <a id="sync-76"></a>`385862` | Phạm vi người xem tin | [message_info_status.go:104](../message_info_status.go#L104) `queryMessageStatus`, [sync.go:2758](../sync.go#L2758) `perform` | [service_message.go:1103](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1103) `MessageService.GetStatus`, [service_group.go:976](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L976) `GroupService.GetStatus` | — | Bản gốc bỏ chính mình và cân nhắc các mốc trạng thái trong bộ nhớ trước khi hỏi lại. |
| <a id="sync-89"></a>`573771` | Kết quả rời nhóm | [group_leave.go:444](../group_leave.go#L444) `departureError`, [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture` | [service_group.go:1434](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1434) `GroupService.Leave` | [group_leave_test.go:18](../group_leave_test.go#L18) `TestGroupLeaveFromPanelAndRestart`, [leave_review_test.go:144](../leave_review_test.go#L144) `TestLeaveEmptyGroupPersistsAndRejoinRespectsLiveChanges` | Xóa mục nhóm trong bộ nhớ sau khi yêu cầu rời thành công. |
| <a id="sync-77"></a>`576975` | Xóa cờ cảm xúc chưa đọc | [reaction_activity.go:79](../reaction_activity.go#L79) `reactionActivity.clearThrough`, [unread.go:349](../unread.go#L349) `unreadState.applyClearUnread` | — | [reaction_activity_test.go:108](../reaction_activity_test.go#L108) `TestPreviewReactionClearCannotClearUnreadMessages` | Điều khiển loại reaction phải độc lập với cờ tin nhắn. |
| <a id="sync-94"></a>`580839` | Xóa hội thoại · bộ điều phối cũ | [conversation_delete.go:20](../conversation_delete.go#L20) `deleteConversationRemote`, [conversation_delete.go:148](../conversation_delete.go#L148) `finishConversationDeletion` | [service_group.go:785](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L785) `GroupService.DeleteConversationAt`, [service_message.go:987](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L987) `MessageService.DeleteConversationAt` | [delete_for_me_regression_test.go:264](../delete_for_me_regression_test.go#L264) `TestDeleteConversationIgnoresUndatedServerReplay` | Bỏ tiền tố nhóm trước khi gửi, giữ riêng mã yêu cầu. |
| <a id="sync-90"></a>`599526` | Rời nhóm · hợp đồng bản cũ | [group_leave.go:322](../group_leave.go#L322) `showGroupDeparture`, [group_leave.go:495](../group_leave.go#L495) `groupMembershipClock.commitDeparture` | [service_group.go:1434](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L1434) `GroupService.Leave` | [group_leave_test.go:18](../group_leave_test.go#L18) `TestGroupLeaveFromPanelAndRestart` | POST nhóm, thiết bị, ngôn ngữ và cờ silent. |
| <a id="sync-78"></a>`599792` | Báo đã xem cảm xúc | [reaction_activity.go:324](../reaction_activity.go#L324) `previewResult.dispatchReactionReads` | [service_message.go:1210](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1210) `MessageService.ReactSeen`, [service_group.go:951](https://github.com/kami2k1/zalo-api/blob/main/service_group.go#L951) `GroupService.ReactSeen` | [reaction_activity_test.go:14](../reaction_activity_test.go#L14) `TestVisibleReactionReceiptIsNotAnOrdinarySeen` | Gửi mã cảm xúc theo uid hoặc groupId. |
| <a id="sync-97"></a>`601853` | Xóa tin cá nhân | [archive_delete.go:96](../archive_delete.go#L96) `archive.DeletedMessageFilter` | [service_message.go:900](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L900) `MessageService.Delete` | [delete_for_me_regression_test.go:19](../delete_for_me_regression_test.go#L19) `TestDeleteForMeKeepsNewMessageWithMatchingCloudCursor`, [delete_for_me_regression_test.go:135](../delete_for_me_regression_test.go#L135) `TestDeleteForMeUsesIndexedTombstonesAcrossRestart` | message/delete nhận danh sách tin và cờ onlyMe, khác xóa cả cuộc trò chuyện. |
| <a id="sync-79"></a>`602362` | Tải mốc đã xem cảm xúc | [reaction_activity.go:285](../reaction_activity.go#L285) `fetchReactionCursors` | [service_message.go:1232](https://github.com/kami2k1/zalo-api/blob/main/service_message.go#L1232) `MessageService.GetLastSeenReact` | [reaction_activity_test.go:123](../reaction_activity_test.go#L123) `TestReconnectReactionReadsOnlyAcceptRequestedConversations` | Truy vấn react/gLastSn riêng cho nhóm và cá nhân. |
| <a id="sync-68"></a>`662296` | Ghép lô mốc đọc | [unread.go:500](../unread.go#L500) `fetchUnreadLastSeen`, [unread.go:792](../unread.go#L792) `network.unreadReconcileIDs`, [unread.go:808](../unread.go#L808) `network.reconcileStoredUnread` | [service_conv.go:53](https://github.com/kami2k1/zalo-api/blob/main/service_conv.go#L53) `ConvService.GetLastSeen` | [read_view_test.go:214](../read_view_test.go#L214) `TestReconcilePrioritizesAllUnreadAndKeepsSuccessfulBatches` | Loại hội thoại đã được xóa cờ, tối đa 50 nhóm và 50 cá nhân mỗi lượt. |
| <a id="sync-92"></a>`858478` | Mốc xóa hội thoại | [conversation_delete.go:11](../conversation_delete.go#L11) `conversationWatermark`, [conversation_delete.go:31](../conversation_delete.go#L31) `findDeletionWatermark` | — | [conversation_delete_test.go:15](../conversation_delete_test.go#L15) `TestDeleteConversationThroughConfirmationAndTransport`, [delete_for_me_regression_test.go:204](../delete_for_me_regression_test.go#L204) `TestDeleteConversationSidebarKeepsNewSelfEcho` | Từ tin cuối lấy chủ sở hữu, mã máy khách và mã toàn cục. Dùng kho tin khi bản xem trước không hợp lệ. |

## `upstream/pc-dist/compact-app-pc.f32c58b63b6f4273a8a4.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-119"></a>`@2943682` | Mã lệnh gợi ý sticker theo từ khóa | [sticker_suggestion.go:117](../sticker_suggestion.go#L117) `stickerSuggestionCache.fetch` | [service_sticker.go:246](https://github.com/kami2k1/zalo-api/blob/main/service_sticker.go#L246) `StickerService.SuggestStickers` | [sticker_suggestion_test.go:28](../sticker_suggestion_test.go#L28) `TestStickerSuggestionOnlyRequestsKnownPhrasesAndCaches` | Bảng định tuyến khai báo 11741 cho gợi ý, tách khỏi lệnh lấy từ điển 11740. |

## `upstream/pc-dist/lazy/main-startup.e7df64fe0566d4b30368.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="sync-44"></a>`@661633` | V1 cũ · bắt đầu chờ gói | [transfer_receive.go:137](../transfer_receive.go#L137) `PhoneTransferManager.waitPolicy`, [transfer_receive.go:327](../transfer_receive.go#L327) `PhoneTransferManager.waitForCrossDB` | [service_cloud.go:572](https://github.com/kami2k1/zalo-api/blob/main/service_cloud.go#L572) `CloudService.GetCrossDB` | [transfer_wait_test.go:102](../transfer_wait_test.go#L102) `TestV1PushWinsBlockedLookupAndDiagnosticsAreRedacted` | Đặt lại bộ đếm khi chuyển sang chờ bản sao lưu. |
| <a id="sync-45"></a>`@662382` | V1 cũ · chuyển sang tải | [transfer_retry.go:30](../transfer_retry.go#L30) `retryMobileDownload`, [transfer_retry.go:50](../transfer_retry.go#L50) `PhoneTransferManager.downloadPhonePackage` | — | [transfer_retry_test.go:36](../transfer_retry_test.go#L36) `TestV1PackageRetryMatchesDownloadPhase`, [transfer_retry_test.go:62](../transfer_retry_test.go#L62) `TestV1PackageRetryStopsOnCancelOrTerminalError` | Xóa hạn chờ gói và áp dụng chính sách thử lại tải tối đa hai lần. |
| <a id="sync-43"></a>`@716591` | V1 cũ · tính thời gian chờ | [transfer_receive.go:137](../transfer_receive.go#L137) `PhoneTransferManager.waitPolicy`, [phone_sync_mode.go:28](../phone_sync_mode.go#L28) `configuredPhoneTransferMode` | [phone_sync_config.go:70](https://github.com/kami2k1/zalo-api/blob/main/phone_sync_config.go#L70) `defaultPhoneSyncConfig` | [transfer_wait_test.go:18](../transfer_wait_test.go#L18) `TestPhoneWaitPolicyAndIndependentPhases` | Thời gian chờ xác nhận trừ phần đã qua, chờ gói dùng hạn riêng. |
| <a id="media-114"></a>`@1001811` | Điều kiện giữ ảnh gốc khi chuyển tiếp | [attachment.go:293](../attachment.go#L293) `sendAttachment` | [service_file.go:171](https://github.com/kami2k1/zalo-api/blob/main/service_file.go#L171) `FileService.UploadPhotoOriginal` | [forward_wire_test.go:176](../forward_wire_test.go#L176) `TestForwardAttachmentFields` | JS kiểm cờ tải ảnh gốc và quyền tải lại. Go có đường gửi HD, cần đối chiếu điều kiện khi chuyển tiếp. |
| <a id="media-113"></a>`@1326757` | Kiểm tra hết hạn và cho bấm thử lại ảnh | [photo_preview_cache.go:217](../photo_preview_cache.go#L217) `photoPreviewFailure`, [photo_viewer.go:1415](../photo_viewer.go#L1415) `photoViewer.fetchFailed` | — | [photo_viewer_failure_test.go:274](../photo_viewer_failure_test.go#L274) `TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL` | Thành phần lỗi mặc định hỏi tính khả dụng của ảnh trước khi cho thử lại. |

## `upstream/pc-dist/shared-worker.f32c58b63b6f4273a8a4.js`

| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |
|---|---|---|---|---|---|
| <a id="media-115"></a>`@71457` | Lọc tin cần tải tự động sau đồng bộ | [transfer_completion.go:40](../transfer_completion.go#L40) `network.refreshTransferredHistory`, [image_prefetch.go:135](../image_prefetch.go#L135) `avatarCache.tickImagePrefetch` | — | — | Worker dùng hạn theo ngày và loại trừ sticker AI. Chưa thấy cùng bộ lọc sau đồng bộ ở Go. |
| <a id="sync-41"></a>`@96024` | V1 cũ · lỗi một bản ghi | [transfer_v1_reader.go:227](../transfer_v1_reader.go#L227) `v1Process.parse`, [transfer_v1_rows.go:475](../transfer_v1_rows.go#L475) `emitV1Rows` | — | [transfer_v1_rows_test.go:323](../transfer_v1_rows_test.go#L323) `TestV1RowsExplicitBinNetFailureKeepsSlot` | Bản worker cũ cũng trả kết quả trống khi BinNet báo lỗi. |
| <a id="sync-42"></a>`@285923` | V2 cũ · phân phối gói | [transfer_batch.go:69](../transfer_batch.go#L69) `PhoneTransferManager.handleV2Batch`, [phone_transfer.go:5198](../phone_transfer.go#L5198) `PhoneTransferManager.receiveVerifyDecryptImportV2` | [client_events.go:1098](https://github.com/kami2k1/zalo-api/blob/main/client_events.go#L1098) `isSyncTransferControl` | [sync_v2_zproto_test.go:304](../sync_v2_zproto_test.go#L304) `TestSyncV2RealTwoPhaseConversationToMessageAndGIDResolution` | Tách các phạm vi sau khi kiểm tra trạng thái yêu cầu. |
