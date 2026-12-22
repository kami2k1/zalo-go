// Layout metrics and icon identifiers for the Go renderer. See docs/LOCAL-ASSETS.md.
package main

const (
	navW        = 64
	navEnd      = 408
	rightW      = 344
	searchH     = 64
	fieldH      = 32
	fieldRadius = 5
	navH        = 56
	rowX        = 8
	rowY        = 4
	rowPad      = 8
	rowR        = 6
	chatPad     = 16
	cardR       = 8
	cardPad     = 12
	headerH     = 68
	itemH       = 48
	avaL        = 48
	avaM        = 40
	avaS        = 32
	badgeH      = 16
	inputInset  = 12
	rowTitleH   = 24
	subGap      = 4

	pcMainDefaultW                = 1000
	pcMainDefaultH                = 720
	pcMainMinW                    = 550
	pcMainMinH                    = 680
	pcLoginW                      = 420
	pcLoginH                      = 644
	pcLoginMinW                   = 420
	pcLoginMinH                   = 620
	pcPTVDefaultW                 = 1000
	pcPTVDefaultH                 = 850
	pcPTVMinW                     = 600
	pcPTVMinH                     = 400
	pcNotifW                      = 352
	pcNotifH                      = 82
	pcNotifMargin                 = 5
	pcTitleBarH                   = 24
	pcTitleBtnW                   = 52
	pcTitleIconSz                 = 18
	pcNavAvatarH                  = 92
	pcNavAvatarTop                = 32
	pcNavBottomPad                = 12
	pcNavIconBox                  = 48
	pcNavIconR                    = 6
	pcNavIconSz                   = 28
	pcNavUnreadOutline            = 2
	pcNavBadgeOutlineSelectedDark = 0x222528
	pcNavBadgeOutlineHoverDark    = 0x2d3034
	pcLoginTitleH                 = 40
	pcLoginWinBtnW                = 40
	pcLoginWinBtnH                = 28
	pcLoginPadY                   = 60
	pcLoginPadX                   = 32
	pcLoginGap                    = 32
	pcLoginSectionGap             = 16
	pcLoginQRBox                  = 250
	pcLoginQRMask                 = 264
	pcLoginQRR                    = 24
	pcLoginQRPad                  = 12
	pcLoginQRImg                  = 176
	pcLoginQRV1Box                = 200
	pcLoginQRV1R                  = 8
	pcLoginScanAva                = 96
	pcLoginReloadSz               = 120
	pcLoginInstrMaxW              = 331
	pcLoginInstrGap               = 12
	pcLoginLogoW                  = 87
	pcLoginLogoH                  = 32
	pcLoginLogoViewW              = 104
	pcLoginLogoViewH              = 39
	pcConvListW                   = 344
	pcConvRowPitch                = 78
	pcConvRowInnerH               = 70
	pcConvSkeletonH               = 72
	pcConvPreviewH                = 18
	pcConvActionSz                = 20
	pcSearchPadX                  = 16
	pcSearchBtnSz                 = 30
	pcSearchBtnIconSz             = 22
	pcFilterBarH                  = 32
	pcFilterPillH                 = 24
	pcFilterPillR                 = 12
	pcTabIndicatorH               = 2
	pcHeaderPadX                  = 16
	pcHeaderTitleH                = 28
	pcHeaderBtnMargin             = 15
	pcSeenAvaSz                   = 15
	pcStatusPillH                 = 22
	pcStatusPillR                 = 12
	pcDatePillR                   = 10
	pcReactListH                  = 22
	pcReactListR                  = 18
	pcReactEmojiSz                = 16
	pcReactLegacyR                = 15
	pcHoverActH                   = 24
	pcHoverActR                   = 6
	pcHoverActW4                  = 116
	pcQuoteBannerH                = 36
	pcQuoteBannerR                = 4
	pcQuoteCardR                  = 6
	pcQuoteLineW                  = 2
	pcQuoteThumbSz                = 40
	pcComposerBarH                = 40
	pcComposerToolbarH            = 46
	pcInputPadY                   = 10
	pcInputScrollMaxH             = 124
	pcRTFMiniH                    = 178
	pcRTFBtnSz                    = 30
	pcRTFIconSz                   = 20
	pcMenuItemH                   = 36
	pcMenuItemLgH                 = 40
	pcMenuItemSubH                = 24
	pcMenuItemR                   = 4
	pcMenuItemPadX                = 10
	pcMenuMinW                    = 140
	pcMenuSubMinW                 = 184
	pcMenuMaxW                    = 270
	pcMenuR                       = 8
	pcMenuPad                     = 4
	pcMenuIconSz                  = 20
	pcMenuIconGap                 = 12
	pcMenuSepH                    = 1
	pcModalDefaultW               = 587
	pcModalMaxH                   = 785
	pcModalR                      = 4
	pcModalHdrH                   = 48
	pcBtnR                        = 3
	pcBtnSmH                      = 24
	pcBtnMdH                      = 32
	pcBtnLgH                      = 40
	pcBtnPadX                     = 16
	pcToastR                      = 5
	pcToastV2R                    = 8
	pcToastV2W                    = 200
	pcBadgeDotSm                  = 8
	pcBadgeDotLg                  = 10
	pcBadgeCntSm                  = 14
	pcBadgeCntLg                  = 16
	pcScrollThumbW                = 4
	pcScrollThumbR                = 2
	pcInfoToolW                   = 84
	pcInfoToolH                   = 78
	pcInfoSecHdrH                 = 40
	pcInfoSecSepH                 = 8
	pcInfoItem2H                  = 64
	pcMediaThumbSm                = 72
	pcMediaThumbLg                = 98
	pcMediaThumbR                 = 4
	pcMentionPopW                 = 300
	pcMentionPopH                 = 300
	pcMentionItemH                = 48
	pcStickerPopW                 = 360
	pcStickerTabH                 = 56
	pcStickerTile                 = 65
	pcEmojiTabH                   = 40
	pcSettingMenuW                = 228
	pcSettingHdrH                 = 56
	pcSettingItemH                = 40
	pcContactMenuH                = 56
	pcContactRowH                 = 64
	pcContactItemH                = 72
	pcContactLabelH               = 47
	pcContactAlphaH               = 32
	pcNotiRowH                    = 68
	pcSearchRowH                  = 72
	pcAppLockW                    = 380
	pcPTVTitleH                   = 28
	pcPTVBottomH                  = 55
	pcPTVSliderW                  = 158
	pcPTVThumb                    = 76
	pcPTVArrowSz                  = 50
	pcAvaXXS                      = 16
	pcAvaXS                       = 24
	pcAvaXL                       = 56
	pcAvaXXL                      = 72
	pcAvaXXLL                     = 80
	pcAvaXXXL                     = 96
	pcFileCardW                   = 376
	pcOACardW                     = 360
	pcLinkThumbSz                 = 75
	pcPollMinW                    = 272
	pcPollMaxW                    = 360
	pcPollCardR                   = 10
	pcReminderW                   = 420
	pcReminder1on1W               = 322
	pcCallCardMinW                = 180
	pcCallMsgMinW                 = 128
	pcCallMsgMaxW                 = 174
	pcVoiceMaxW                   = 265
	pcLocMaxW                     = 240
	pcContactCardH                = 135
	pcLabelDotSz                  = 10
	pcAlbumMaxW                   = 450
	pcAlbumMinW                   = 270
	pcAlbumTargetH                = 180
	pcAlbumGap                    = 2
	pcAlbumRadius                 = 8
	pcAlbumMinH                   = 68
	pcAlbumMinItemW               = 88
	pcAlbumMinVideoW              = 100
	pcAlbumMaxRowThresh           = 550
	pcAlbumMaxRowClamp            = 250
	pcAlbumMaxMerged              = 3
	pcAlbumDynLimit               = 10
	pcAlbumFitLoss                = 30
	pcAlbumSqTile                 = 90
	pcFont10                      = 10
	pcFont12                      = 12
	pcFont13                      = 13
	pcFont14                      = 14
	pcFont15                      = 15
	pcFont16                      = 16
	pcFont18                      = 18
	pcFont24                      = 24
	pcFont32                      = 32
	pcFontH1                      = 38
	pcFontH2                      = 32
	pcFontH3                      = 24
	pcFontH4                      = 18
	pcFontChatTitle               = 16
	pcFontInput                   = 15
	pcFontBody                    = 14
	pcFontSmall                   = 13
	pcFontFootnote                = 12
	pcFontBadge                   = 10
	pcSpaceXXS                    = 4
	pcSpaceXS                     = 8
	pcSpaceSM                     = 12
	pcSpaceMD                     = 16
	pcSpaceLG                     = 20
	pcSpaceXL                     = 24
	pcSpaceXXL                    = 32
	pcWeightLight                 = 200
	pcWeightThin                  = 300
	pcWeightRegular               = 400
	pcWeightMedium                = 500
	pcWeightSemibold              = 500
	pcWeightBold                  = 600
	pcWeightExtraBold             = 800
	pcWeightBlack                 = 900

	mainDefaultW      = pcMainDefaultW
	mainDefaultH      = pcMainDefaultH
	mainMinW          = pcMainMinW
	mainMinH          = pcMainMinH
	loginW            = pcLoginW
	loginH            = pcLoginH
	loginMinW         = pcLoginMinW
	loginMinH         = pcLoginMinH
	ptvDefaultW       = pcPTVDefaultW
	ptvDefaultH       = pcPTVDefaultH
	ptvMinW           = pcPTVMinW
	ptvMinH           = pcPTVMinH
	notifW            = pcNotifW
	notifH            = pcNotifH
	notifMargin       = pcNotifMargin
	titleBarH         = pcTitleBarH
	navAvatarH        = pcNavAvatarH
	navAvatarTop      = pcNavAvatarTop
	navIconBox        = pcNavIconBox
	navIconR          = pcNavIconR
	navIconSz         = pcNavIconSz
	navUnreadOutline  = pcNavUnreadOutline
	loginTitleH       = pcLoginTitleH
	loginWinBtnW      = pcLoginWinBtnW
	loginWinBtnH      = pcLoginWinBtnH
	loginPadY         = pcLoginPadY
	loginPadX         = pcLoginPadX
	loginGap          = pcLoginGap
	loginSectionGap   = pcLoginSectionGap
	loginQRBox        = pcLoginQRBox
	loginQRMask       = pcLoginQRMask
	loginQRR          = pcLoginQRR
	loginQRPad        = pcLoginQRPad
	loginQRImg        = pcLoginQRImg
	loginQRV1Box      = pcLoginQRV1Box
	loginQRV1R        = pcLoginQRV1R
	loginScanAva      = pcLoginScanAva
	loginReloadSz     = pcLoginReloadSz
	loginInstrMaxW    = pcLoginInstrMaxW
	loginInstrGap     = pcLoginInstrGap
	loginLogoW        = pcLoginLogoW
	loginLogoH        = pcLoginLogoH
	loginLogoViewW    = pcLoginLogoViewW
	loginLogoViewH    = pcLoginLogoViewH
	convListW         = pcConvListW
	convRowPitch      = pcConvRowPitch
	convRowInnerH     = pcConvRowInnerH
	convSkeletonH     = pcConvSkeletonH
	convPreviewH      = pcConvPreviewH
	convActionSz      = pcConvActionSz
	searchPadX        = pcSearchPadX
	searchBtnSz       = pcSearchBtnSz
	searchBtnIconSz   = pcSearchBtnIconSz
	filterBarH        = pcFilterBarH
	filterPillH       = pcFilterPillH
	filterPillR       = pcFilterPillR
	tabIndicatorH     = pcTabIndicatorH
	headerPadX        = pcHeaderPadX
	headerTitleH      = pcHeaderTitleH
	headerBtnMargin   = pcHeaderBtnMargin
	seenAvaSz         = pcSeenAvaSz
	statusPillH       = pcStatusPillH
	statusPillR       = pcStatusPillR
	datePillR         = pcDatePillR
	reactListH        = pcReactListH
	reactListR        = pcReactListR
	reactEmojiSz      = pcReactEmojiSz
	reactLegacyR      = pcReactLegacyR
	hoverActH         = pcHoverActH
	hoverActR         = pcHoverActR
	hoverActW4        = pcHoverActW4
	quoteBannerH      = pcQuoteBannerH
	quoteBannerR      = pcQuoteBannerR
	quoteCardR        = pcQuoteCardR
	quoteLineW        = pcQuoteLineW
	quoteThumbSz      = pcQuoteThumbSz
	composerBarH      = pcComposerBarH
	composerToolbarH  = pcComposerToolbarH
	inputPadY         = pcInputPadY
	inputScrollMaxH   = pcInputScrollMaxH
	rtfMiniH          = pcRTFMiniH
	rtfBtnSz          = pcRTFBtnSz
	rtfIconSz         = pcRTFIconSz
	menuItemH         = pcMenuItemH
	menuItemLgH       = pcMenuItemLgH
	menuItemSubH      = pcMenuItemSubH
	menuItemR         = pcMenuItemR
	menuItemPadX      = pcMenuItemPadX
	menuR             = pcMenuR
	menuPad           = pcMenuPad
	menuIconSz        = pcMenuIconSz
	menuIconGap       = pcMenuIconGap
	modalDefaultW     = pcModalDefaultW
	modalMaxH         = pcModalMaxH
	modalR            = pcModalR
	modalHdrH         = pcModalHdrH
	btnR              = pcBtnR
	btnSmH            = pcBtnSmH
	btnMdH            = pcBtnMdH
	btnLgH            = pcBtnLgH
	btnPadX           = pcBtnPadX
	toastR            = pcToastR
	toastV2R          = pcToastV2R
	toastV2W          = pcToastV2W
	badgeDotSm        = pcBadgeDotSm
	badgeDotLg        = pcBadgeDotLg
	badgeCntSm        = pcBadgeCntSm
	badgeCntLg        = pcBadgeCntLg
	scrollThumbW      = pcScrollThumbW
	scrollThumbR      = pcScrollThumbR
	infoToolW         = pcInfoToolW
	infoToolH         = pcInfoToolH
	infoSecHdrH       = pcInfoSecHdrH
	infoSecSepH       = pcInfoSecSepH
	infoItem2H        = pcInfoItem2H
	mediaThumbSm      = pcMediaThumbSm
	mediaThumbLg      = pcMediaThumbLg
	mediaThumbR       = pcMediaThumbR
	mentionPopW       = pcMentionPopW
	mentionPopH       = pcMentionPopH
	mentionItemH      = pcMentionItemH
	stickerPopW       = pcStickerPopW
	stickerTabH       = pcStickerTabH
	stickerTile       = pcStickerTile
	emojiTabH         = pcEmojiTabH
	settingMenuW      = pcSettingMenuW
	settingHdrH       = pcSettingHdrH
	settingItemH      = pcSettingItemH
	contactMenuH      = pcContactMenuH
	contactRowH       = pcContactRowH
	contactItemH      = pcContactItemH
	contactLabelH     = pcContactLabelH
	contactAlphaH     = pcContactAlphaH
	notiRowH          = pcNotiRowH
	searchRowH        = pcSearchRowH
	appLockW          = pcAppLockW
	ptvTitleH         = pcPTVTitleH
	ptvBottomH        = pcPTVBottomH
	ptvSliderW        = pcPTVSliderW
	ptvThumb          = pcPTVThumb
	ptvArrowSz        = pcPTVArrowSz
	avaXXS            = pcAvaXXS
	avaXS             = pcAvaXS
	avaXL             = pcAvaXL
	avaXXL            = pcAvaXXL
	avaXXLL           = pcAvaXXLL
	avaXXXL           = pcAvaXXXL
	fileCardW         = pcFileCardW
	oaCardW           = pcOACardW
	linkThumbSz       = pcLinkThumbSz
	pollMinW          = pcPollMinW
	pollMaxW          = pcPollMaxW
	pollCardR         = pcPollCardR
	reminderW         = pcReminderW
	reminder1on1W     = pcReminder1on1W
	callCardMinW      = pcCallCardMinW
	callMsgMinW       = pcCallMsgMinW
	callMsgMaxW       = pcCallMsgMaxW
	voiceMaxW         = pcVoiceMaxW
	locMaxW           = pcLocMaxW
	contactCardH      = pcContactCardH
	labelDotSz        = pcLabelDotSz
	albumMaxW         = pcAlbumMaxW
	albumMinW         = pcAlbumMinW
	albumTargetH      = pcAlbumTargetH
	albumGap          = pcAlbumGap
	albumRadius       = pcAlbumRadius
	albumMinH         = pcAlbumMinH
	albumMinItemW     = pcAlbumMinItemW
	albumMinVideoW    = pcAlbumMinVideoW
	albumMaxRowThresh = pcAlbumMaxRowThresh
	albumMaxRowClamp  = pcAlbumMaxRowClamp
	albumMaxMerged    = pcAlbumMaxMerged
	albumDynLimit     = pcAlbumDynLimit
	albumFitLoss      = pcAlbumFitLoss
	albumSqTile       = pcAlbumSqTile
	font10            = pcFont10
	font12            = pcFont12
	font13            = pcFont13
	font14            = pcFont14
	font15            = pcFont15
	font16            = pcFont16
	font18            = pcFont18
	font24            = pcFont24
	font32            = pcFont32
	fontH1            = pcFontH1
	fontH2            = pcFontH2
	fontH3            = pcFontH3
	fontH4            = pcFontH4
	fontChatTitle     = pcFontChatTitle
	fontInput         = pcFontInput
	fontBody          = pcFontBody
	fontSmall         = pcFontSmall
	fontFootnote      = pcFontFootnote
	fontBadge         = pcFontBadge
	spaceXXS          = pcSpaceXXS
	spaceXS           = pcSpaceXS
	spaceSM           = pcSpaceSM
	spaceMD           = pcSpaceMD
	spaceLG           = pcSpaceLG
	spaceXL           = pcSpaceXL
	spaceXXL          = pcSpaceXXL
	weightLight       = pcWeightLight
	weightThin        = pcWeightThin
	weightRegular     = pcWeightRegular
	weightMedium      = pcWeightMedium
	weightSemibold    = pcWeightSemibold
	weightBold        = pcWeightBold
	weightExtraBold   = pcWeightExtraBold
	weightBlack       = pcWeightBlack

	pcBrandBlue uint32 = 0x0068ff
)

type rgbaColor struct {
	rgb uint32
	a   uint8
}

type accentSwatch struct {
	bg, bgBold, bgSubtle, border, borderBold, borderSubtle, icon, text uint32
}

type accentSet struct {
	blue, green, grey, orange, pink, purple, red, skyblue, steal, stealblue, yellow accentSwatch
}

type callPalette struct {
	backdrop, window, canvas, pill, button, buttonOffBg, buttonOffFG, endCall, meter, fg, sub, border uint32
}

type pcSVGInfo struct {
	viewW, viewH float32
	fill         uint32
	path         string
}

type palette struct {
	bg, fg, sub, soft, accent, nav, navFG, navOn, selected, hover, chat, tile, field, sent, received, line, lightLine, err, canvas, label, titleBar, subtle, subtleBg, surfaceSubtle, surfaceOverlay, pinned, bgDisabled, navHover, navIconOff, leftMenu, leftMenuHover, leftMenuSelected, lineBold, dividerBold, border, borderSubtle, borderBold, borderFocus, borderAdmin, borderHover, borderErr, borderSuccess, borderWarn, fieldHover, fieldFocus, inputOutlineBg, inputFocusBorder, inputSelBg, btnPrimary, btnPrimaryHover, btnPrimaryPress, btnPrimaryOff, btnPrimaryFG, btnPrimaryOffFG, btnTonal, tonalBg, btnTonalHover, btnTonalPress, btnTonalFG, tileHover, tilePress, btnDanger, btnDangerHover, btnDangerPress, btnDangerFG, btnDangerTonal, btnDangerTonalHover, btnDangerTonalFG, sentSelected, recvSelected, sentQuoteBg, sentQuoteSelected, recvQuoteBg, recvQuoteSelected, quoteFG, mentionFG, searchMark, jumpHighlight, reactBg, sysPillBg, stampPillBg, bubbleTime, bubbleTimeMuted, vttBtnBg, vttBtnHover, badgeRed, redDot, badgeMuted, mutedBadge, orangeDot, greyDot, onlineDot, success, warning, fgDisabled, onColor, onColorDisabled, link, linkHover, linkPress, tabText, iconPrimary, iconHoverBg, iconDisabled, activeBg, activeOffBg, scrollThumb, closeHoverBg, infoBg, notiUnreadBg, neutralInfoBg, errBg, successBg, warnBg, tipBg, toastBg, ptvBg, ptvBar, ptvSlider, ptvTitle uint32
	scrim, scrimSubtle, scrimBold, toastAlpha, stampAlpha, sysPillAlpha, floatingMenuAlpha, inputSelAlpha, vttBtnAlpha, vttBtnHoverAlpha, borderAlpha, dividerBoldAlpha, dividerOnColorAlpha, controlAlpha, controlAlphaHover, shadowBubble, shadowBubbleInset, shadowOverlay, shadowOverlayDrop, shadowOverflow                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       rgbaColor
	accents                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            accentSet
}

var day = palette{bg: 0xffffff, fg: 0x081b3a, sub: 0x5a6981, soft: 0x77859c, accent: 0x005ae0, nav: 0x005ae0, navFG: 0xffffff, navOn: 0x0044a8, selected: 0xe5f1ff, hover: 0xf1f2f4, chat: 0xebecf0, tile: 0xe5e7eb, field: 0xf1f2f4, sent: 0xe5f1ff, received: 0xffffff, line: 0xd9d9d9, lightLine: 0xf2f2f2, err: 0xc31818, canvas: 0xe5e7eb, label: 0x5a6981, titleBar: 0xe5e7eb, subtle: 0xebecf0, subtleBg: 0xebecf0, surfaceSubtle: 0xebecf0, surfaceOverlay: 0xf6f7f9, pinned: 0xf8f8f9, bgDisabled: 0xe5e7eb, navHover: 0x004dbe, navIconOff: 0x80adf0, leftMenu: 0x005ae0, leftMenuHover: 0x0045ad, leftMenuSelected: 0x00378a, lineBold: 0xd9d9d9, dividerBold: 0xd9d9d9, border: 0xd9d9d9, borderSubtle: 0xe6e6e6, borderBold: 0x808080, borderFocus: 0x005ae0, borderAdmin: 0x66a6ff, borderHover: 0xbfbfbf, borderErr: 0xc31818, borderSuccess: 0x37b361, borderWarn: 0xe0ac00, fieldHover: 0xe5e7eb, fieldFocus: 0xffffff, inputOutlineBg: 0xffffff, inputFocusBorder: 0x3384ff, inputSelBg: 0xbfe1ff, btnPrimary: 0x0068ff, btnPrimaryHover: 0x0045ad, btnPrimaryPress: 0x00378a, btnPrimaryOff: 0xadd1ff, btnPrimaryFG: 0xffffff, btnPrimaryOffFG: 0xf0f7ff, btnTonal: 0xe5f1ff, tonalBg: 0xe5f1ff, btnTonalHover: 0xc7e0ff, btnTonalPress: 0xadd1ff, btnTonalFG: 0x0045ad, tileHover: 0xc6cad2, tilePress: 0xafb5c1, btnDanger: 0xc31818, btnDangerHover: 0x9a1313, btnDangerPress: 0x7b0f0f, btnDangerFG: 0xffffff, btnDangerTonal: 0xfbe4e4, btnDangerTonalHover: 0xf9cdcd, btnDangerTonalFG: 0xc31818, sentSelected: 0xc7e0ff, recvSelected: 0xc7e0ff, sentQuoteBg: 0xc7e0ff, sentQuoteSelected: 0xadd1ff, recvQuoteBg: 0xebecf0, recvQuoteSelected: 0xadd1ff, quoteFG: 0x44546f, mentionFG: 0x0068ff, searchMark: 0xffcd29, jumpHighlight: 0xe5f8ff, reactBg: 0xffffff, sysPillBg: 0xfcfcfd, stampPillBg: 0xbcbdc0, bubbleTime: 0x44546f, bubbleTimeMuted: 0x808080, vttBtnBg: 0xe6f0ff, vttBtnHover: 0xd9e8ff, badgeRed: 0xc31818, redDot: 0xc31818, badgeMuted: 0x8b96a7, mutedBadge: 0x8b96a7, orangeDot: 0xe05a00, greyDot: 0x8b96a7, onlineDot: 0x37b361, success: 0x37b361, warning: 0xe0ac00, fgDisabled: 0x8b96a7, onColor: 0xffffff, onColorDisabled: 0xafb5c1, link: 0x0068ff, linkHover: 0x0045ad, linkPress: 0x00378a, tabText: 0x5a6981, iconPrimary: 0x081b3a, iconHoverBg: 0xe5e7eb, iconDisabled: 0x9aa2b2, activeBg: 0x0068ff, activeOffBg: 0xadd1ff, scrollThumb: 0xb5b5b5, closeHoverBg: 0xd91b1b, infoBg: 0xf0f7ff, notiUnreadBg: 0xf0f7ff, neutralInfoBg: 0xf1f2f4, errBg: 0xfdf1f1, successBg: 0xf4fbf6, warnBg: 0xfffbf0, tipBg: 0x00378a, toastBg: 0x191919, ptvBg: 0x141414, ptvBar: 0x545454, ptvSlider: 0x212121, ptvTitle: 0x333333, scrim: rgbaColor{rgb: 0x000000, a: 140}, scrimSubtle: rgbaColor{rgb: 0x000000, a: 64}, scrimBold: rgbaColor{rgb: 0x000000, a: 179}, toastAlpha: rgbaColor{rgb: 0x000000, a: 230}, stampAlpha: rgbaColor{rgb: 0x000000, a: 51}, sysPillAlpha: rgbaColor{rgb: 0xffffff, a: 217}, floatingMenuAlpha: rgbaColor{rgb: 0xffffff, a: 204}, inputSelAlpha: rgbaColor{rgb: 0x0085ff, a: 64}, vttBtnAlpha: rgbaColor{rgb: 0x0068ff, a: 26}, vttBtnHoverAlpha: rgbaColor{rgb: 0x0068ff, a: 38}, borderAlpha: rgbaColor{rgb: 0x000000, a: 38}, dividerBoldAlpha: rgbaColor{rgb: 0x000000, a: 38}, dividerOnColorAlpha: rgbaColor{rgb: 0xffffff, a: 204}, controlAlpha: rgbaColor{rgb: 0x000000, a: 153}, controlAlphaHover: rgbaColor{rgb: 0x000000, a: 179}, shadowBubble: rgbaColor{rgb: 0x152747, a: 64}, shadowBubbleInset: rgbaColor{rgb: 0x000000, a: 0}, shadowOverlay: rgbaColor{rgb: 0x152747, a: 77}, shadowOverlayDrop: rgbaColor{rgb: 0x152747, a: 38}, shadowOverflow: rgbaColor{rgb: 0x152747, a: 38}, accents: accentSet{blue: accentSwatch{bg: 0x0068ff, bgBold: 0x00378a, bgSubtle: 0xf0f7ff, border: 0x0068ff, borderBold: 0x00378a, borderSubtle: 0xc7e0ff, icon: 0x005ae0, text: 0x005ae0}, green: accentSwatch{bg: 0x2b974f, bgBold: 0x1f7a3d, bgSubtle: 0xd5f1de, border: 0x37b361, borderBold: 0x1f7a3d, borderSubtle: 0xd5f1de, icon: 0x37b361, text: 0x37b361}, grey: accentSwatch{bg: 0xc6cad2, bgBold: 0x5a6981, bgSubtle: 0xebecf0, border: 0x9aa2b2, borderBold: 0x5a6981, borderSubtle: 0xe5e7eb, icon: 0x5a6981, text: 0x5a6981}, orange: accentSwatch{bg: 0xff7e29, bgBold: 0x8a3700, bgSubtle: 0xfff0e5, border: 0xff7e29, borderBold: 0x8a3700, borderSubtle: 0xffddc7, icon: 0xe05a00, text: 0xe05a00}, pink: accentSwatch{bg: 0xda62ac, bgBold: 0x943d73, bgSubtle: 0xffe5f5, border: 0xda62ac, borderBold: 0x943d73, borderSubtle: 0xfdd0ec, icon: 0xae4787, text: 0xae4787}, purple: accentSwatch{bg: 0x6f3fcf, bgBold: 0x371c6e, bgSubtle: 0xf0ebfa, border: 0x6f3fcf, borderBold: 0x371c6e, borderSubtle: 0xe0d6f5, icon: 0x47248f, text: 0x47248f}, red: accentSwatch{bg: 0xd91b1b, bgBold: 0x7b0f0f, bgSubtle: 0xfbe4e4, border: 0xd91b1b, borderBold: 0x7b0f0f, borderSubtle: 0xf9cdcd, icon: 0xc31818, text: 0xc31818}, skyblue: accentSwatch{bg: 0x0fc3ff, bgBold: 0x00678a, bgSubtle: 0xe5f8ff, border: 0x0fc3ff, borderBold: 0x00678a, borderSubtle: 0xc7f1ff, icon: 0x0086b3, text: 0x0086b3}, steal: accentSwatch{bg: 0x2ac5bb, bgBold: 0x197670, bgSubtle: 0xeafbf9, border: 0x2ac5bb, borderBold: 0x197670, borderSubtle: 0xd1f5f3, icon: 0x24a89f, text: 0x24a89f}, stealblue: accentSwatch{bg: 0x507fb4, bgBold: 0x274362, bgSubtle: 0xe2e9f1, border: 0x507fb4, borderBold: 0x274362, borderSubtle: 0xd9e2ed, icon: 0x426d9e, text: 0x426d9e}, yellow: accentSwatch{bg: 0xffcd29, bgBold: 0x8a6a00, bgSubtle: 0xfff7e0, border: 0xfac000, borderBold: 0x8a6a00, borderSubtle: 0xfff2c7, icon: 0xe0ac00, text: 0xe0ac00}}}
var night = palette{bg: 0x22262b, fg: 0xdfe2e7, sub: 0x9facbc, soft: 0x738296, accent: 0x66a6ff, nav: 0x121416, navFG: 0xdfe2e7, navOn: 0x1e2022, selected: 0x1f344d, hover: 0x2d3136, chat: 0x16191d, tile: 0x2c323a, field: 0x16191d, sent: 0x1f344d, received: 0x282d33, line: 0x383c40, lightLine: 0x2d3136, err: 0xe94949, canvas: 0x121416, label: 0x9facbc, titleBar: 0x121416, subtle: 0x1d2025, subtleBg: 0x1d2025, surfaceSubtle: 0x16191d, surfaceOverlay: 0x151719, pinned: 0x1d2025, bgDisabled: 0x1d2025, navHover: 0x2a2c2d, navIconOff: 0x8c99ab, leftMenu: 0x1d2025, leftMenuHover: 0x16191d, leftMenuSelected: 0x121416, lineBold: 0x181b1e, dividerBold: 0x181b1e, border: 0x4e5155, borderSubtle: 0x43474b, borderBold: 0x919395, borderFocus: 0x66a6ff, borderAdmin: 0x426d9e, borderHover: 0x16191d, borderErr: 0xe94949, borderSuccess: 0x6acd8b, borderWarn: 0xffcd29, fieldHover: 0x1d2025, fieldFocus: 0x22262b, inputOutlineBg: 0x16191d, inputFocusBorder: 0x66a6ff, inputSelBg: 0x1a3e60, btnPrimary: 0x005ae0, btnPrimaryHover: 0x3384ff, btnPrimaryPress: 0x0045ad, btnPrimaryOff: 0x00378a, btnPrimaryFG: 0xdfe2e7, btnPrimaryOffFG: 0x0068ff, btnTonal: 0x00378a, tonalBg: 0x00378a, btnTonalHover: 0x002b6b, btnTonalPress: 0x002152, btnTonalFG: 0x8fbfff, tileHover: 0x38404a, tilePress: 0x1d2025, btnDanger: 0x9a1313, btnDangerHover: 0xc31818, btnDangerPress: 0x7b0f0f, btnDangerFG: 0xdfe2e7, btnDangerTonal: 0x5f0c0c, btnDangerTonalHover: 0x7b0f0f, btnDangerTonalFG: 0xed6e6e, sentSelected: 0x111e2c, recvSelected: 0x22262b, sentQuoteBg: 0x162436, sentQuoteSelected: 0x0b141d, recvQuoteBg: 0x22262b, recvQuoteSelected: 0x16191d, quoteFG: 0xd4d7de, mentionFG: 0x66a6ff, searchMark: 0x8a6a00, jumpHighlight: 0x002e3d, reactBg: 0x1d2025, sysPillBg: 0x222528, stampPillBg: 0x222528, bubbleTime: 0xd4d7de, bubbleTimeMuted: 0x949699, vttBtnBg: 0x223652, vttBtnHover: 0x1e3c66, badgeRed: 0xe94949, redDot: 0xe94949, badgeMuted: 0x596473, mutedBadge: 0x596473, orangeDot: 0xff7e29, greyDot: 0xafb5c1, onlineDot: 0x6acd8b, success: 0x6acd8b, warning: 0xffcd29, fgDisabled: 0x738296, onColor: 0xffffff, onColorDisabled: 0x454e59, link: 0x66a6ff, linkHover: 0x8fbfff, linkPress: 0x0045ad, tabText: 0xb6c1cf, iconPrimary: 0xdfe2e7, iconHoverBg: 0x44546f, iconDisabled: 0x738296, activeBg: 0x66a6ff, activeOffBg: 0x002b6b, scrollThumb: 0x595959, closeHoverBg: 0xd91b1b, infoBg: 0x002152, notiUnreadBg: 0x001029, neutralInfoBg: 0x16191d, errBg: 0x360707, successBg: 0x104c24, warnBg: 0x523f00, tipBg: 0x8fbfff, toastBg: 0x030404, ptvBg: 0x141414, ptvBar: 0x545454, ptvSlider: 0x212121, ptvTitle: 0x333333, scrim: rgbaColor{rgb: 0x000000, a: 153}, scrimSubtle: rgbaColor{rgb: 0x000000, a: 77}, scrimBold: rgbaColor{rgb: 0x000000, a: 179}, toastAlpha: rgbaColor{rgb: 0x000000, a: 230}, stampAlpha: rgbaColor{rgb: 0xffffff, a: 13}, sysPillAlpha: rgbaColor{rgb: 0xffffff, a: 13}, floatingMenuAlpha: rgbaColor{rgb: 0xffffff, a: 26}, inputSelAlpha: rgbaColor{rgb: 0x0085ff, a: 64}, vttBtnAlpha: rgbaColor{rgb: 0x0068ff, a: 38}, vttBtnHoverAlpha: rgbaColor{rgb: 0x0068ff, a: 64}, borderAlpha: rgbaColor{rgb: 0xffffff, a: 51}, dividerBoldAlpha: rgbaColor{rgb: 0x000000, a: 77}, dividerOnColorAlpha: rgbaColor{rgb: 0x000000, a: 128}, controlAlpha: rgbaColor{rgb: 0x000000, a: 153}, controlAlphaHover: rgbaColor{rgb: 0x000000, a: 179}, shadowBubble: rgbaColor{rgb: 0x030404, a: 128}, shadowBubbleInset: rgbaColor{rgb: 0xbcd6f0, a: 20}, shadowOverlay: rgbaColor{rgb: 0x030404, a: 128}, shadowOverlayDrop: rgbaColor{rgb: 0x030404, a: 89}, shadowOverflow: rgbaColor{rgb: 0x030404, a: 143}, accents: accentSet{blue: accentSwatch{bg: 0x0068ff, bgBold: 0x8fbfff, bgSubtle: 0x00183d, border: 0x66a6ff, borderBold: 0x8fbfff, borderSubtle: 0x002152, icon: 0x66a6ff, text: 0x66a6ff}, green: accentSwatch{bg: 0x4bc377, bgBold: 0xa7e2bb, bgSubtle: 0x0b381a, border: 0x4bc377, borderBold: 0xa7e2bb, borderSubtle: 0x104c24, icon: 0x88d7a3, text: 0x88d7a3}, grey: accentSwatch{bg: 0x454e59, bgBold: 0x8c99ab, bgSubtle: 0x16191d, border: 0x454e59, borderBold: 0x8c99ab, borderSubtle: 0x282d33, icon: 0x38404a, text: 0x8c99ab}, orange: accentSwatch{bg: 0xff6905, bgBold: 0xffbc8f, bgSubtle: 0x3d1800, border: 0xff6905, borderBold: 0xffbc8f, borderSubtle: 0x522100, icon: 0xff9d5c, text: 0xff9d5c}, pink: accentSwatch{bg: 0xda62ac, bgBold: 0xf797d2, bgSubtle: 0x502540, border: 0xda62ac, borderBold: 0xf797d2, borderSubtle: 0x693053, icon: 0xea85c3, text: 0xea85c3}, purple: accentSwatch{bg: 0x6f3fcf, bgBold: 0xb9a1e8, bgSubtle: 0x180c31, border: 0x6f3fcf, borderBold: 0xb9a1e8, borderSubtle: 0x211041, icon: 0xa385e0, text: 0xa385e0}, red: accentSwatch{bg: 0xd91b1b, bgBold: 0xf39b9b, bgSubtle: 0x360707, border: 0xd91b1b, borderBold: 0xf39b9b, borderSubtle: 0x490909, icon: 0xed6e6e, text: 0xed6e6e}, skyblue: accentSwatch{bg: 0x0fc3ff, bgBold: 0x8ae2ff, bgSubtle: 0x003d52, border: 0x0fc3ff, borderBold: 0x8ae2ff, borderSubtle: 0x003d52, icon: 0x66d9ff, text: 0x66d9ff}, steal: accentSwatch{bg: 0x2ac5bb, bgBold: 0x9aeae4, bgSubtle: 0x0b3230, border: 0x2ac5bb, borderBold: 0x9aeae4, borderSubtle: 0x0e4440, icon: 0x78e2db, text: 0x78e2db}, stealblue: accentSwatch{bg: 0x507fb4, bgBold: 0xb2c5dc, bgSubtle: 0x111e2c, border: 0x507fb4, borderBold: 0xb2c5dc, borderSubtle: 0x17283b, icon: 0x8eabcd, text: 0x8eabcd}, yellow: accentSwatch{bg: 0xfac000, bgBold: 0xffe58f, bgSubtle: 0x3d2f00, border: 0xfac000, borderBold: 0xffe58f, borderSubtle: 0x523f00, icon: 0xffd95c, text: 0xffd95c}}}
var pcCallPalette = callPalette{backdrop: 0x121416, window: 0x1d2025, canvas: 0x16191d, pill: 0x2c323a, button: 0x38404a, buttonOffBg: 0xdfe2e7, buttonOffFG: 0x22262b, endCall: 0xd91b1b, meter: 0x4bc377, fg: 0xdfe2e7, sub: 0x9facbc, border: 0x454e59}
var pcLabelColors = [8]uint32{0xd91b1b, 0xf31bc8, 0xff6905, 0xfac000, 0x4bc377, 0x2ac5bb, 0x0068ff, 0x6f3fcf}
var pcRTFColors = [5]uint32{0x050a19, 0x15a85f, 0xf7b503, 0xf27806, 0xdb342e}
var pcRTFFontSizes = [4]int{13, 15, 18, 20}
var pcAvatarPalette = [7]uint32{0x0066ff, 0x0fc3ff, 0x37b361, 0xeb5e00, 0x5a2db4, 0x6f3fcf, 0xda62ac}

var pcAssets = map[string]string{
	"avatar_zalo":                          "assets/pc/avatar_zalo.png",
	"call-incoming-audio":                  "assets/pc/call-incoming-audio.svg",
	"call-incoming-missed-audio":           "assets/pc/call-incoming-missed-audio.svg",
	"call-incoming-missed-audio-grayscale": "assets/pc/call-incoming-missed-audio-grayscale.svg",
	"call-incoming-missed-video":           "assets/pc/call-incoming-missed-video.svg",
	"call-incoming-missed-video-grayscale": "assets/pc/call-incoming-missed-video-grayscale.svg",
	"call-incoming-video":                  "assets/pc/call-incoming-video.svg",
	"call-outgoing-audio":                  "assets/pc/call-outgoing-audio.svg",
	"call-outgoing-missed-audio":           "assets/pc/call-outgoing-missed-audio.svg",
	"call-outgoing-missed-video":           "assets/pc/call-outgoing-missed-video.svg",
	"call-outgoing-video":                  "assets/pc/call-outgoing-video.svg",
	"call-rejected-audio":                  "assets/pc/call-rejected-audio.svg",
	"call-rejected-video":                  "assets/pc/call-rejected-video.svg",
	"chat_bubble_map":                      "assets/pc/chat_bubble_map.png",
	"contact-card--OA":                     "assets/pc/contact-card--OA.svg",
	"contact-card--user":                   "assets/pc/contact-card--user.svg",
	"Cry_24_emoji":                         "assets/pc/Cry_24_emoji.svg",
	"dark":                                 "assets/pc/dark.png",
	"e2ee-lock":                            "assets/pc/e2ee-lock.svg",
	"File_Ai_48_Colored":                   "assets/pc/File_Ai_48_Colored.svg",
	"File_Attachment_48_Colored":           "assets/pc/File_Attachment_48_Colored.svg",
	"File_Code_48_Colored":                 "assets/pc/File_Code_48_Colored.svg",
	"File_Dmg_48_Colored":                  "assets/pc/File_Dmg_48_Colored.svg",
	"File_Empty_48_Colored":                "assets/pc/File_Empty_48_Colored.svg",
	"File_Excel_48_Colored":                "assets/pc/File_Excel_48_Colored.svg",
	"File_Folder_48_Colored":               "assets/pc/File_Folder_48_Colored.svg",
	"File_Image_48_Colored":                "assets/pc/File_Image_48_Colored.svg",
	"File_Mov_48_Colored":                  "assets/pc/File_Mov_48_Colored.svg",
	"File_Music_48_Colored":                "assets/pc/File_Music_48_Colored.svg",
	"File_Pdf_48_Colored":                  "assets/pc/File_Pdf_48_Colored.svg",
	"File_Powerpoint_48_Colored":           "assets/pc/File_Powerpoint_48_Colored.svg",
	"File_Pts_48_Colored":                  "assets/pc/File_Pts_48_Colored.svg",
	"File_Sketch_48_Colored":               "assets/pc/File_Sketch_48_Colored.svg",
	"File_System_48_Colored":               "assets/pc/File_System_48_Colored.svg",
	"File_Txt_48_Colored":                  "assets/pc/File_Txt_48_Colored.svg",
	"File_Word_48_Colored":                 "assets/pc/File_Word_48_Colored.svg",
	"File_Xml_48_Colored":                  "assets/pc/File_Xml_48_Colored.svg",
	"File_Zip_48_Colored":                  "assets/pc/File_Zip_48_Colored.svg",
	"Heart_24_emoji":                       "assets/pc/Heart_24_emoji.svg",
	"icn_mentionall":                       "assets/pc/icn_mentionall.png",
	"light":                                "assets/pc/light.png",
	"Like_24_emoji":                        "assets/pc/Like_24_emoji.svg",
	"logo-new":                             "assets/logo-new.svg",
	"media-auto-downloading":               "assets/pc/media-auto-downloading.svg",
	"media-expired":                        "assets/pc/media-expired.svg",
	"media-expired-soon":                   "assets/pc/media-expired-soon.svg",
	"media-success-circle":                 "assets/pc/media-success-circle.svg",
	"on-cloud":                             "assets/pc/on-cloud.svg",
	"Play-Circle-Opacity":                  "assets/pc/Play-Circle-Opacity.svg",
	"Rage_24_emoji":                        "assets/pc/Rage_24_emoji.svg",
	"Smile_24_emoji":                       "assets/pc/Smile_24_emoji.svg",
	"Surprised_24_emoji":                   "assets/pc/Surprised_24_emoji.svg",
	"system":                               "assets/pc/system.png",
	"system_avatar":                        "assets/pc/system_avatar.png",
	"Verified_24_Filled":                   "assets/pc/Verified_24_Filled.svg",
	"z-cloud-no":                           "assets/pc/z-cloud-no.svg",
	"z-cloud-yes":                          "assets/pc/z-cloud-yes.svg",
	"zl-logo":                              "assets/pc/zl-logo.png",
}

var pcSVGMeta = map[string]pcSVGInfo{
	"call-incoming-audio":                  {viewW: 24, viewH: 24, fill: 0x72808e, path: "assets/pc/call-incoming-audio.svg"},
	"call-incoming-missed-audio":           {viewW: 24, viewH: 24, fill: 0xdb342e, path: "assets/pc/call-incoming-missed-audio.svg"},
	"call-incoming-missed-audio-grayscale": {viewW: 24, viewH: 24, fill: 0x72808e, path: "assets/pc/call-incoming-missed-audio-grayscale.svg"},
	"call-incoming-missed-video":           {viewW: 24, viewH: 25, fill: 0xdb342e, path: "assets/pc/call-incoming-missed-video.svg"},
	"call-incoming-missed-video-grayscale": {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-incoming-missed-video-grayscale.svg"},
	"call-incoming-video":                  {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-incoming-video.svg"},
	"call-outgoing-audio":                  {viewW: 24, viewH: 24, fill: 0x72808e, path: "assets/pc/call-outgoing-audio.svg"},
	"call-outgoing-missed-audio":           {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-outgoing-missed-audio.svg"},
	"call-outgoing-missed-video":           {viewW: 24, viewH: 24, fill: 0x72808e, path: "assets/pc/call-outgoing-missed-video.svg"},
	"call-outgoing-video":                  {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-outgoing-video.svg"},
	"call-rejected-audio":                  {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-rejected-audio.svg"},
	"call-rejected-video":                  {viewW: 24, viewH: 25, fill: 0x72808e, path: "assets/pc/call-rejected-video.svg"},
	"contact-card--OA":                     {viewW: 306, viewH: 135, fill: 0x0e68dd, path: "assets/pc/contact-card--OA.svg"},
	"contact-card--user":                   {viewW: 306, viewH: 135, fill: 0x0e68dd, path: "assets/pc/contact-card--user.svg"},
	"Cry_24_emoji":                         {viewW: 24, viewH: 24, fill: 0x7f362d, path: "assets/pc/Cry_24_emoji.svg"},
	"e2ee-lock":                            {viewW: 43, viewH: 40, fill: 0x000000, path: "assets/pc/e2ee-lock.svg"},
	"File_Ai_48_Colored":                   {viewW: 48, viewH: 48, fill: 0xde640d, path: "assets/pc/File_Ai_48_Colored.svg"},
	"File_Attachment_48_Colored":           {viewW: 48, viewH: 48, fill: 0x5fcbf2, path: "assets/pc/File_Attachment_48_Colored.svg"},
	"File_Code_48_Colored":                 {viewW: 48, viewH: 48, fill: 0xf8944e, path: "assets/pc/File_Code_48_Colored.svg"},
	"File_Dmg_48_Colored":                  {viewW: 48, viewH: 48, fill: 0x52a0ff, path: "assets/pc/File_Dmg_48_Colored.svg"},
	"File_Empty_48_Colored":                {viewW: 48, viewH: 48, fill: 0x5fcbf2, path: "assets/pc/File_Empty_48_Colored.svg"},
	"File_Excel_48_Colored":                {viewW: 48, viewH: 48, fill: 0x34b764, path: "assets/pc/File_Excel_48_Colored.svg"},
	"File_Folder_48_Colored":               {viewW: 48, viewH: 48, fill: 0x000000, path: "assets/pc/File_Folder_48_Colored.svg"},
	"File_Image_48_Colored":                {viewW: 48, viewH: 48, fill: 0x7fd2ce, path: "assets/pc/File_Image_48_Colored.svg"},
	"File_Mov_48_Colored":                  {viewW: 48, viewH: 48, fill: 0x9271d6, path: "assets/pc/File_Mov_48_Colored.svg"},
	"File_Music_48_Colored":                {viewW: 48, viewH: 48, fill: 0x9271d6, path: "assets/pc/File_Music_48_Colored.svg"},
	"File_Pdf_48_Colored":                  {viewW: 48, viewH: 48, fill: 0xf9827f, path: "assets/pc/File_Pdf_48_Colored.svg"},
	"File_Powerpoint_48_Colored":           {viewW: 48, viewH: 48, fill: 0xf17732, path: "assets/pc/File_Powerpoint_48_Colored.svg"},
	"File_Pts_48_Colored":                  {viewW: 48, viewH: 48, fill: 0x006af5, path: "assets/pc/File_Pts_48_Colored.svg"},
	"File_Sketch_48_Colored":               {viewW: 48, viewH: 48, fill: 0xfccf53, path: "assets/pc/File_Sketch_48_Colored.svg"},
	"File_System_48_Colored":               {viewW: 48, viewH: 48, fill: 0x8eabcd, path: "assets/pc/File_System_48_Colored.svg"},
	"File_Txt_48_Colored":                  {viewW: 48, viewH: 48, fill: 0x5fcbf2, path: "assets/pc/File_Txt_48_Colored.svg"},
	"File_Word_48_Colored":                 {viewW: 48, viewH: 48, fill: 0x52a0ff, path: "assets/pc/File_Word_48_Colored.svg"},
	"File_Xml_48_Colored":                  {viewW: 48, viewH: 48, fill: 0xf8944e, path: "assets/pc/File_Xml_48_Colored.svg"},
	"File_Zip_48_Colored":                  {viewW: 48, viewH: 48, fill: 0x9271d6, path: "assets/pc/File_Zip_48_Colored.svg"},
	"Heart_24_emoji":                       {viewW: 24, viewH: 24, fill: 0x000000, path: "assets/pc/Heart_24_emoji.svg"},
	"Like_24_emoji":                        {viewW: 24, viewH: 24, fill: 0x000000, path: "assets/pc/Like_24_emoji.svg"},
	"logo-new":                             {viewW: 104, viewH: 39, fill: 0x0068ff, path: "assets/logo-new.svg"},
	"media-auto-downloading":               {viewW: 17, viewH: 17, fill: 0x7589a3, path: "assets/pc/media-auto-downloading.svg"},
	"media-expired":                        {viewW: 16, viewH: 16, fill: 0x7589a3, path: "assets/pc/media-expired.svg"},
	"media-expired-soon":                   {viewW: 17, viewH: 16, fill: 0x3384ff, path: "assets/pc/media-expired-soon.svg"},
	"media-success-circle":                 {viewW: 16, viewH: 16, fill: 0x2b974f, path: "assets/pc/media-success-circle.svg"},
	"on-cloud":                             {viewW: 17, viewH: 17, fill: 0x3384ff, path: "assets/pc/on-cloud.svg"},
	"Play-Circle-Opacity":                  {viewW: 65, viewH: 65, fill: 0x000000, path: "assets/pc/Play-Circle-Opacity.svg"},
	"Rage_24_emoji":                        {viewW: 24, viewH: 24, fill: 0x5d2212, path: "assets/pc/Rage_24_emoji.svg"},
	"Smile_24_emoji":                       {viewW: 24, viewH: 24, fill: 0x49160e, path: "assets/pc/Smile_24_emoji.svg"},
	"Surprised_24_emoji":                   {viewW: 24, viewH: 24, fill: 0x93582f, path: "assets/pc/Surprised_24_emoji.svg"},
	"Verified_24_Filled":                   {viewW: 24, viewH: 24, fill: 0xf59300, path: "assets/pc/Verified_24_Filled.svg"},
	"z-cloud-no":                           {viewW: 19, viewH: 19, fill: 0xababab, path: "assets/pc/z-cloud-no.svg"},
	"z-cloud-yes":                          {viewW: 19, viewH: 19, fill: 0x0068ff, path: "assets/pc/z-cloud-yes.svg"},
}

var icons = map[string]rune{
	"1":                                      0xea00,
	"1_24_Line":                              0xea05,
	"2":                                      0xea01,
	"2_24_Line":                              0xea06,
	"3":                                      0xea02,
	"3_24_Line":                              0xea07,
	"4":                                      0xea03,
	"4_24_Line":                              0xea08,
	"5":                                      0xea04,
	"5_24_Line":                              0xea09,
	"5_Plus_24_Line":                         0xea0a,
	"5plus":                                  0xea0b,
	"about-icon":                             0xea0c,
	"active-TabNetwork":                      0xea0d,
	"add":                                    0xea12,
	"add_option":                             0xea0e,
	"add-group-member":                       0xea0f,
	"add-image":                              0xea10,
	"add-product":                            0xea11,
	"AddTodo_24_Line":                        0xea13,
	"AddUser_24_Line":                        0xea14,
	"AiSticker_24_Filled":                    0xea15,
	"AiSticker_24_Line":                      0xea16,
	"AIStickerBadgeIcon_Test":                0xea17,
	"Alert_24_Filled":                        0xea18,
	"Alert_24_Line":                          0xea19,
	"alert-circle":                           0xea1a,
	"Arrow_Right_16_Line":                    0xea1b,
	"Arrow_Right_24_Line":                    0xea1c,
	"ArrowExtend_20_Line":                    0xea1d,
	"ArrowLeft_24_Line":                      0xea1e,
	"ArrowRight_24_Line":                     0xea1f,
	"ArrowSyncFailed_24_Line":                0xea20,
	"assignee":                               0xea21,
	"Attach_24_Line":                         0xea22,
	"auto-reply-tab":                         0xea23,
	"AutoReply_24_Line":                      0xea24,
	"away":                                   0xea25,
	"back":                                   0xea26,
	"Backup_24_Line":                         0xea27,
	"bagde-promote":                          0xea28,
	"BagdeNew":                               0xea29,
	"Bank_24_Line":                           0xea2a,
	"bell-slash":                             0xea2b,
	"Biztool_28_Filled":                      0xea2c,
	"Biztool_28_Line":                        0xea2d,
	"Biztool_32_Filled":                      0xea2e,
	"Biztool_32_Line":                        0xea2f,
	"Block_24_Line":                          0xea30,
	"Block_Download_24_Filled":               0xea31,
	"Block_Download_24_Line":                 0xea32,
	"Block_Screenshot_24_Line":               0xea33,
	"block-account":                          0xea34,
	"BlockMessage_24_Line":                   0xea35,
	"BlockSharing_24_Filled":                 0xea36,
	"BlockSharing_24_Line":                   0xea37,
	"bold":                                   0xea39,
	"Bold_24_Line":                           0xea38,
	"Broadcast_24_Line":                      0xea3a,
	"broadcast-avatar":                       0xea3b,
	"broadcast-message-tab":                  0xea3c,
	"Bullet-list_24_Line":                    0xea3d,
	"busy":                                   0xea3e,
	"calendar":                               0xea40,
	"Calendar_16_Line":                       0xea3f,
	"Call_24_Line":                           0xea41,
	"call_maximize":                          0xea42,
	"call_minimize":                          0xea43,
	"Call-Receive":                           0xea44,
	"Call-To":                                0xea45,
	"camera":                                 0xea47,
	"Camera_24_Line":                         0xea46,
	"CaptionOff_24_Line":                     0xea48,
	"CaptionOn_24_Filled":                    0xea49,
	"capture":                                0xea4c,
	"capture-radiobtn_checked":               0xea4a,
	"capture-radiobtn_unchecked":             0xea4b,
	"caret-down":                             0xea4d,
	"caret-left":                             0xea4e,
	"caret-right":                            0xea4f,
	"caret-up":                               0xea50,
	"Catalog_24_Filled":                      0xea51,
	"Catalog_24_Line":                        0xea52,
	"catalog_tutorial":                       0xea53,
	"cc-user":                                0xea54,
	"chartempty":                             0xea55,
	"chat_bubble_icon_call_incoming":         0xea56,
	"chat_bubble_icon_call_outgoing":         0xea57,
	"chat_bubble_icon_misscall":              0xea58,
	"chat_bubble_voice_btn_stop":             0xea59,
	"chat-call-menu-video-16":                0xea5a,
	"chat-call-menu-voice-14":                0xea5b,
	"chat-menu-more":                         0xea5d,
	"chat-menu-more-hover":                   0xea5c,
	"chat-video-icon-float":                  0xea5e,
	"chat-video-icon-setting":                0xea5f,
	"chatbar-attach":                         0xea60,
	"chatbar-contact":                        0xea61,
	"chatbar-emoji":                          0xea62,
	"chatbar-file":                           0xea63,
	"chatbar-folder":                         0xea64,
	"chatbar-icon-cloud":                     0xea65,
	"chatbar-icon-contact":                   0xea66,
	"chatbar-icon-drive":                     0xea67,
	"chatbar-icon-mention":                   0xea68,
	"chatbar-icon-more":                      0xea6a,
	"chatbar-icon-more-input":                0xea69,
	"chatbar-icon-photo":                     0xea6b,
	"chatbar-icon-poll":                      0xea6c,
	"chatbar-important":                      0xea6d,
	"chatbar-mention":                        0xea6e,
	"chatbar-more":                           0xea6f,
	"chatbar-photo":                          0xea70,
	"chatbar-poll-icon":                      0xea71,
	"chatbar-quick-reply":                    0xea72,
	"chatbar-reminder":                       0xea73,
	"chatbar-rtf":                            0xea74,
	"chatbar-screenshot":                     0xea76,
	"chatbar-screenshot-z":                   0xea75,
	"chatbar-sticker":                        0xea77,
	"chatbar-todo":                           0xea78,
	"ChatHelp_24_Filled":                     0xea79,
	"ChatHelp_24_Line":                       0xea7a,
	"check":                                  0xea84,
	"Check_16_Line":                          0xea7b,
	"Check_24_Line":                          0xea7c,
	"Check_24_Round":                         0xea7d,
	"Check_24_Square":                        0xea7f,
	"Check_24_Square_filled":                 0xea7e,
	"Check_Circle_24_Filled":                 0xea80,
	"check_success":                          0xea81,
	"check-circle":                           0xea83,
	"check-circle-o":                         0xea82,
	"checkbox-checked":                       0xea85,
	"checkbox-icon24":                        0xea86,
	"checkbox-square":                        0xea87,
	"checkbox-unchecked":                     0xea88,
	"Chevron_Double_Down_32_Line":            0xea89,
	"Chevron_Double_Up_32_Line":              0xea8a,
	"Chevron_Down_24_Filled":                 0xea8b,
	"Chevron_Down_24_Line":                   0xea8c,
	"Chevron_Left_24_Filled":                 0xea8d,
	"Chevron_Left_24_Line":                   0xea8e,
	"Chevron_Right_24_Filled":                0xea8f,
	"Chevron_Right_24_Line":                  0xea90,
	"Chevron_Up_24_Filled":                   0xea91,
	"Chevron_Up_24_Line":                     0xea92,
	"chevron-down":                           0xea93,
	"chevron-left":                           0xea94,
	"chevron-right":                          0xea95,
	"chevron-up":                             0xea96,
	"circle-o-notch":                         0xea97,
	"CircleInformation_24_Line":              0xea98,
	"circleX-icon":                           0xea99,
	"clear":                                  0xea9a,
	"Clock_24_Filled":                        0xea9b,
	"Clock_24_Line":                          0xea9c,
	"Clockwise_24_Line":                      0xea9d,
	"close":                                  0xeaa1,
	"close_18":                               0xea9e,
	"close_24":                               0xeaa0,
	"Close_24_Line":                          0xea9f,
	"cloud":                                  0xeaac,
	"Cloud_24_Filled":                        0xeaa2,
	"Cloud_24_Line":                          0xeaa3,
	"Cloud_28_Filled":                        0xeaa4,
	"Cloud_28_Line":                          0xeaa5,
	"Cloud_32_Filled":                        0xeaa6,
	"Cloud_32_Line":                          0xeaa7,
	"cloud_download_16_line":                 0xeaa8,
	"cloud_success_16_line":                  0xeaa9,
	"cloud_uncloud_16_line":                  0xeaaa,
	"cloud_upload_16_line":                   0xeaab,
	"CloudDownload_24_Filled":                0xeaad,
	"CloudDownload_24_Line":                  0xeaae,
	"CloudSuccess_24_Filled":                 0xeaaf,
	"CloudSuccess_24_Line":                   0xeab0,
	"CloudUpload_24_Filled":                  0xeab1,
	"CloudUpload_24_Line":                    0xeab2,
	"collapse":                               0xeab4,
	"Collapse_24_Line":                       0xeab3,
	"combined-shape":                         0xeab5,
	"Comment_24_Filled":                      0xeab6,
	"Comment_24_Line":                        0xeab7,
	"Community_16_Filled":                    0xeab8,
	"Community_Create_24_Line":               0xeab9,
	"Community_List_24_Line":                 0xeaba,
	"CommunityRequest_24_Line":               0xeabb,
	"Connection_Lost_24_Line":                0xeabc,
	"contact":                                0xeac2,
	"Contact_28_Filled":                      0xeabd,
	"Contact_28_Line":                        0xeabe,
	"Contact_32_Filled":                      0xeabf,
	"Contact_32_Line":                        0xeac0,
	"contact-icon-add":                       0xeac1,
	"conv-icon-new-tab":                      0xeac3,
	"Copy_24_Filled":                         0xeac4,
	"Copy_24_Line":                           0xeac5,
	"copy-icon":                              0xeac6,
	"CounterClockwise_24_Line":               0xeac7,
	"create-todo":                            0xeac8,
	"crown":                                  0xeaca,
	"crown-2":                                0xeac9,
	"Cry_24_emoji":                           0xeacb,
	"csc-icon-bottom":                        0xeacc,
	"csc-menu-icon-emoji":                    0xeacd,
	"csc-menu-icon-forward":                  0xeace,
	"csc-menu-icon-more":                     0xeacf,
	"csc-menu-icon-quote":                    0xead0,
	"csc-menu-icon-reaction":                 0xead1,
	"csc-menu-icon-sendtome":                 0xead2,
	"csc-menu-icon-star":                     0xead3,
	"dachon":                                 0xead4,
	"database-alert":                         0xead5,
	"DataOther_24_Line":                      0xead6,
	"DecreaseIndent_24_Line":                 0xead7,
	"Descrease-indent_24_Line":               0xead8,
	"desktop-typing":                         0xead9,
	"DesktopDone_24_Line":                    0xeada,
	"DesktopSync_24_Line":                    0xeadb,
	"DocDownload_24_Line":                    0xeadc,
	"dotnoti-remind":                         0xeadd,
	"DouChevron_Up_24_Line":                  0xeade,
	"down":                                   0xeae0,
	"down-tip":                               0xeadf,
	"download":                               0xeae3,
	"Download_24_Line":                       0xeae1,
	"Download-bold_24_Filled":                0xeae2,
	"DownloadApp_24_Line":                    0xeae4,
	"Drag_24_Line":                           0xeae5,
	"dropdown":                               0xeae6,
	"Duo_Check_24_Line":                      0xeae7,
	"e2ee-lock-li":                           0xeae8,
	"e2ee-outline-lock":                      0xeae9,
	"e2ee-outline-unlock":                    0xeaea,
	"e2ee-solid-lock":                        0xeaec,
	"e2ee-solid-lock-2":                      0xeaeb,
	"e2ee-solid-unlock":                      0xeaed,
	"edit":                                   0xeaf3,
	"Edit_1_24_Line":                         0xeaee,
	"Edit_2_24_Line":                         0xeaef,
	"edit-drag":                              0xeaf0,
	"edit-icon":                              0xeaf1,
	"edit-name":                              0xeaf2,
	"ellipsis-v":                             0xeaf4,
	"emoji_-1":                               0xeaf5,
	"emoji_0":                                0xeaf6,
	"emoji_1":                                0xeaf7,
	"emoji_2":                                0xeaf8,
	"Emoji_24_Line":                          0xeaf9,
	"emoji_3":                                0xeafa,
	"emoji_4":                                0xeafb,
	"emoji_5":                                0xeafc,
	"emoji_6":                                0xeafd,
	"emoji_7":                                0xeafe,
	"emoji_8":                                0xeaff,
	"empty-list":                             0xeb01,
	"empty-list_24_Filled":                   0xeb00,
	"emptylist":                              0xeb02,
	"Erase_24_Line":                          0xeb03,
	"error-24":                               0xeb04,
	"error-40":                               0xeb05,
	"error-sync-db":                          0xeb06,
	"Exit_24_Line":                           0xeb07,
	"exit-right-arrow":                       0xeb08,
	"ExitFullscreen_24_Filled":               0xeb09,
	"Expand_24_Line":                         0xeb0a,
	"expired-video":                          0xeb0b,
	"Export":                                 0xeb0e,
	"export-import-status-done":              0xeb0c,
	"export-import-status-running":           0xeb0d,
	"Extend_16_Line":                         0xeb0f,
	"Extend_24_Line":                         0xeb10,
	"eye":                                    0xeb13,
	"Eye_Off_24_Line":                        0xeb11,
	"Eye_On_24_Line":                         0xeb12,
	"facebook":                               0xeb14,
	"failed-end":                             0xeb15,
	"failed-lock":                            0xeb16,
	"FavoriteOutline":                        0xeb17,
	"FavoriteSolid":                          0xeb18,
	"fetching-error":                         0xeb19,
	"File_24_Filled":                         0xeb1a,
	"File_24_Line":                           0xeb1b,
	"File_Format_24_Filled":                  0xeb1c,
	"File_Storage":                           0xeb1d,
	"file-cancel":                            0xeb1e,
	"file-comments-icon":                     0xeb1f,
	"file-icon-download":                     0xeb20,
	"file-icon-drive":                        0xeb21,
	"file-icon-dropbox":                      0xeb22,
	"file-icon-recent":                       0xeb23,
	"file-icon-stt-download":                 0xeb25,
	"file-icon-stt-download-2":               0xeb24,
	"file-menu-icon-file":                    0xeb26,
	"file-menu-icon-folder":                  0xeb27,
	"file-preview-close":                     0xeb28,
	"file-preview-download-icon":             0xeb29,
	"file-preview-icon":                      0xeb2a,
	"file-view":                              0xeb2b,
	"FileDownloadZRF":                        0xeb2c,
	"FileEdit_24_Line":                       0xeb2d,
	"fill-checkbox-square":                   0xeb2e,
	"filter":                                 0xeb31,
	"filter-check":                           0xeb2f,
	"filter-icon-clear":                      0xeb30,
	"Folder_24_FIlled":                       0xeb32,
	"Folder_24_Line":                         0xeb33,
	"font-size":                              0xeb34,
	"footer-remind":                          0xeb35,
	"footer-reply":                           0xeb36,
	"frame-icon-close":                       0xeb37,
	"frame-icon-lock":                        0xeb38,
	"frame-icon-maximize":                    0xeb39,
	"frame-icon-minimize":                    0xeb3a,
	"frame-icon-restoredown":                 0xeb3b,
	"Friend_List_24_Line":                    0xeb3c,
	"FriendReq_24_Line":                      0xeb3d,
	"full-disk":                              0xeb3e,
	"Fullscreen_24_Filled":                   0xeb3f,
	"fullscreen-icon":                        0xeb40,
	"gear":                                   0xeb41,
	"GGdrive_24_Line":                        0xeb42,
	"Grid":                                   0xeb43,
	"Group_24_Line":                          0xeb44,
	"Group_Create_24_Line":                   0xeb45,
	"group_icon_copy":                        0xeb46,
	"group_icon_link":                        0xeb47,
	"group_icon_refresh":                     0xeb48,
	"group_icon_share":                       0xeb49,
	"Group_List_24_Line":                     0xeb4a,
	"group-block":                            0xeb4b,
	"group-card":                             0xeb4c,
	"group-remove":                           0xeb4d,
	"group-warning":                          0xeb4e,
	"groupboard-icon-poll-add":               0xeb4f,
	"GroupRequest_24_Line":                   0xeb50,
	"header-icon-groupboard":                 0xeb51,
	"header-icon-member":                     0xeb52,
	"headerchat-icon-member":                 0xeb53,
	"Heart_24_emoji":                         0xeb54,
	"HideTranslate_24_Line":                  0xeb55,
	"hover-mode":                             0xeb56,
	"ic_add":                                 0xeb57,
	"ic_arrow_down":                          0xeb58,
	"ic_arrow_up":                            0xeb59,
	"ic_baotiendo":                           0xeb5a,
	"ic_botheodoi":                           0xeb5b,
	"ic_checkbox_circle_normal":              0xeb5e,
	"ic_checkbox_circle_selected":            0xeb5f,
	"ic_checkbox_normal":                     0xeb60,
	"ic_checkbox_selected":                   0xeb61,
	"ic_checkbox_tick":                       0xeb5c,
	"ic_checkbox_untick":                     0xeb5d,
	"ic_chinhsua":                            0xeb62,
	"ic_close":                               0xeb63,
	"ic_cloud_24_context":                    0xeb64,
	"ic_drag":                                0xeb65,
	"ic_edit":                                0xeb66,
	"ic_file":                                0xeb67,
	"ic_fw":                                  0xeb68,
	"ic_nhacnho":                             0xeb69,
	"ic_nhanviec":                            0xeb6a,
	"ic_plus":                                0xeb6b,
	"ic_proxy":                               0xeb6c,
	"ic_revert":                              0xeb6d,
	"ic_setting_general":                     0xeb6e,
	"ic_setting_tienich":                     0xeb6f,
	"ic_setting_tinnhan":                     0xeb70,
	"ic_show_checklist":                      0xeb71,
	"ic_Stranger_Solid_24":                   0xeb72,
	"ic_them":                                0xeb73,
	"ic_thongke":                             0xeb74,
	"ic_tick":                                0xeb75,
	"ic_toigiao":                             0xeb76,
	"ic_trash":                               0xeb77,
	"ic_voices":                              0xeb78,
	"ic-error":                               0xeb79,
	"icn_todo_csc_complete":                  0xeb7a,
	"icn_todo_csc_detail":                    0xeb7b,
	"icn_todo_csc_list":                      0xeb7c,
	"icn_todo_csc_ping":                      0xeb7d,
	"icn_todo_csc_reopen":                    0xeb7e,
	"icn_todo_list_menu":                     0xeb87,
	"icn_todo_list_menu_complete":            0xeb7f,
	"icn_todo_list_menu_confirm":             0xeb80,
	"icn_todo_list_menu_delete":              0xeb81,
	"icn_todo_list_menu_detail":              0xeb82,
	"icn_todo_list_menu_jump":                0xeb83,
	"icn_todo_list_menu_ping":                0xeb84,
	"icn_todo_list_menu_reopen":              0xeb85,
	"icn_todo_list_menu_reply":               0xeb86,
	"icn_todo_mobile_comment_active":         0xeb88,
	"icn_todo_mobile_comment_normal":         0xeb89,
	"icn_todo_mobile_status_accepted":        0xeb8a,
	"icn_todo_mobile_status_completed":       0xeb8b,
	"icn_todo_mobile_status_open":            0xeb8c,
	"icn_todo_mobile_status_working":         0xeb8e,
	"icn_todo_mobile_status_working_multi":   0xeb8d,
	"icn-acceptfriend":                       0xeb8f,
	"icn-addfriend":                          0xeb90,
	"icn-commongroup":                        0xeb91,
	"icn-createmeeting":                      0xeb92,
	"icn-database":                           0xeb93,
	"icn-feedback-fix":                       0xeb94,
	"icn-joinmeeting":                        0xeb95,
	"icn-meetinglist":                        0xeb96,
	"icn-todo-csc-reopen":                    0xeb97,
	"icn-todo-list-checkbox-checked":         0xeb98,
	"icn-todo-list-checkbox-empty":           0xeb99,
	"icn-todo-list-edit":                     0xeb9a,
	"icn-todo-list-menu-detail":              0xeb9b,
	"icn-todo-normal":                        0xeb9c,
	"icn-todo-selected":                      0xeb9d,
	"ico-add-member":                         0xeb9e,
	"icon_attention_circle":                  0xeb9f,
	"icon_clock_16":                          0xeba0,
	"icon_sort":                              0xeba1,
	"icon-add-friend":                        0xeba2,
	"icon-auto-clockwise":                    0xeba3,
	"icon-call":                              0xeba4,
	"icon-collapse":                          0xeba5,
	"icon-delete":                            0xeba6,
	"icon-disconnect":                        0xeba7,
	"icon-encrypted":                         0xeba8,
	"icon-expand":                            0xeba9,
	"icon-eye-24":                            0xebaa,
	"icon-feedback":                          0xebab,
	"icon-friend-list-outline":               0xebac,
	"icon-gif":                               0xebad,
	"icon-group-list-outline":                0xebae,
	"icon-lock-24":                           0xebaf,
	"icon-mention":                           0xebb0,
	"icon-outline-add-member":                0xebb1,
	"icon-outline-add-new-contact":           0xebb2,
	"icon-outline-add-nhom-chung":            0xebb3,
	"icon-outline-add-to-group":              0xebb4,
	"icon-outline-admin":                     0xebb5,
	"icon-outline-anonymous":                 0xebb6,
	"icon-outline-apprearance":               0xebb7,
	"icon-outline-ask":                       0xebb8,
	"icon-outline-audio":                     0xebb9,
	"icon-outline-bank-card":                 0xebba,
	"icon-outline-block":                     0xebbb,
	"icon-outline-chat":                      0xebbc,
	"icon-outline-clock":                     0xebbd,
	"icon-outline-contact":                   0xebbe,
	"icon-outline-copy":                      0xebbf,
	"icon-outline-create-group":              0xebc0,
	"icon-outline-doodle":                    0xebc1,
	"icon-outline-drag":                      0xebc2,
	"icon-outline-ecard-msg":                 0xebc3,
	"icon-outline-edit":                      0xebc4,
	"icon-outline-exit":                      0xebc5,
	"icon-outline-expired-time":              0xebc6,
	"icon-outline-file":                      0xebc7,
	"icon-outline-files":                     0xebc9,
	"icon-outline-files-3":                   0xebc8,
	"icon-outline-folder":                    0xebca,
	"icon-outline-go-to-chat":                0xebcb,
	"icon-outline-hidden":                    0xebcc,
	"icon-outline-hide-poll-preview":         0xebcd,
	"icon-outline-link":                      0xebce,
	"icon-outline-location":                  0xebcf,
	"icon-outline-lock":                      0xebd0,
	"icon-outline-member":                    0xebd1,
	"icon-outline-menu":                      0xebd2,
	"icon-outline-message":                   0xebd3,
	"icon-outline-minus":                     0xebd4,
	"icon-outline-multi-choices":             0xebd5,
	"icon-outline-network":                   0xebd6,
	"icon-outline-new-window":                0xebd7,
	"icon-outline-nhom-chung":                0xebd8,
	"icon-outline-noted":                     0xebd9,
	"icon-outline-notification":              0xebda,
	"icon-outline-pc":                        0xebdb,
	"icon-outline-phone":                     0xebdc,
	"icon-outline-photo":                     0xebdd,
	"icon-outline-picture":                   0xebde,
	"icon-outline-poll":                      0xebdf,
	"icon-outline-reload":                    0xebe0,
	"icon-outline-reminder":                  0xebe1,
	"icon-outline-remove-account":            0xebe2,
	"icon-outline-repeat":                    0xebe3,
	"icon-outline-report":                    0xebe4,
	"icon-outline-search":                    0xebe5,
	"icon-outline-setting":                   0xebe6,
	"icon-outline-settings":                  0xebe7,
	"icon-outline-share":                     0xebe8,
	"icon-outline-sticker":                   0xebe9,
	"icon-outline-sync":                      0xebea,
	"icon-outline-todo-2":                    0xebeb,
	"icon-outline-tranfer-2":                 0xebec,
	"icon-outline-transfer":                  0xebed,
	"icon-outline-trash":                     0xebee,
	"icon-outline-trophy":                    0xebef,
	"icon-outline-video":                     0xebf1,
	"icon-outline-video-2":                   0xebf0,
	"icon-outline-voice-msg":                 0xebf2,
	"icon-photo":                             0xebf3,
	"icon-play":                              0xebf4,
	"icon-poll-chart":                        0xebf5,
	"icon-quote":                             0xebf6,
	"icon-request-list-outline":              0xebf7,
	"icon-solid-alert":                       0xebf8,
	"icon-solid-arrow-down":                  0xebf9,
	"icon-solid-arrow-up":                    0xebfa,
	"icon-solid-camera":                      0xebfb,
	"icon-solid-checked":                     0xebfc,
	"icon-solid-close":                       0xebfe,
	"icon-solid-close-2":                     0xebfd,
	"icon-solid-down":                        0xec00,
	"icon-solid-down-1":                      0xebff,
	"icon-solid-download":                    0xec01,
	"icon-solid-filter-noti-tab":             0xec02,
	"icon-solid-important":                   0xec04,
	"icon-solid-important-noti-tab":          0xec03,
	"icon-solid-label-filled":                0xec05,
	"icon-solid-left":                        0xec06,
	"icon-solid-lock":                        0xec08,
	"icon-solid-lock-2":                      0xec07,
	"icon-solid-mention-noti-tab":            0xec0e,
	"icon-solid-mention-noti-tab-2":          0xec09,
	"icon-solid-mention-noti-tab-3":          0xec0a,
	"icon-solid-mention-noti-tab-background": 0xec0d,
	"icon-solid-mention-noti-tab-background-1": 0xec0b,
	"icon-solid-mention-noti-tab-background-2": 0xec0c,
	"icon-solid-more":                          0xec0f,
	"icon-solid-muted":                         0xec10,
	"icon-solid-pin":                           0xec11,
	"icon-solid-remove-account":                0xec12,
	"icon-solid-right":                         0xec13,
	"icon-solid-stopwatch":                     0xec14,
	"icon-solid-up":                            0xec15,
	"icon-solid-urgent-noti-tab":               0xec16,
	"icon-suggest-gif":                         0xec17,
	"icon-suggest-mention-user":                0xec18,
	"icon-suggest-sticker":                     0xec19,
	"icon-suggest-sync":                        0xec1a,
	"icon-todo-hoatdong-1":                     0xec1b,
	"icon-voice":                               0xec1c,
	"icon-x":                                   0xec1d,
	"img-retry":                                0xec1e,
	"important":                                0xec21,
	"Important_24_Filled":                      0xec1f,
	"Important_24_Line":                        0xec20,
	"inactive-TabNetwork":                      0xec22,
	"increase-indent":                          0xec24,
	"Increase-indent_24_Line":                  0xec23,
	"IncreaseIndent_24_Line":                   0xec25,
	"Indeterminate_24_Round":                   0xec26,
	"Indeterminate_24_Square":                  0xec27,
	"Info_16_Filled":                           0xec28,
	"info_16_line":                             0xec29,
	"Info_24_Filled":                           0xec2a,
	"Info_24_Line":                             0xec2b,
	"info-40":                                  0xec2c,
	"infomation-24":                            0xec2d,
	"Internet_16_Line":                         0xec2e,
	"Internet_24_Line":                         0xec2f,
	"invalid-qrcode":                           0xec30,
	"italic":                                   0xec32,
	"Italic_24_Line":                           0xec31,
	"jump-msg":                                 0xec33,
	"jump-newmsg":                              0xec34,
	"Jumpmsg_24_Line":                          0xec35,
	"Key_24_Filled":                            0xec36,
	"Key_24_Line":                              0xec37,
	"key-enter":                                0xec38,
	"key-esc":                                  0xec39,
	"key-left":                                 0xec3a,
	"key-right":                                0xec3b,
	"key-up":                                   0xec3c,
	"KikiAssistant_28_Filled":                  0xec3d,
	"KikiAssistant_28_Line":                    0xec3e,
	"leave-icon":                               0xec3f,
	"light-bulb":                               0xec41,
	"light-bulb-2":                             0xec40,
	"lightbulb":                                0xec42,
	"Like_24_emoji":                            0xec43,
	"Link_24_Line":                             0xec44,
	"link-thumb":                               0xec45,
	"list-ul":                                  0xec46,
	"Lock_24_Line":                             0xec47,
	"markall":                                  0xec48,
	"Maximize_24_Line":                         0xec49,
	"media":                                    0xec56,
	"media_folder":                             0xec4a,
	"Media_Photo":                              0xec4b,
	"media-auto-downloading":                   0xec4c,
	"media-bg-menu":                            0xec4d,
	"media-copy":                               0xec4e,
	"media-expired":                            0xec50,
	"media-expired-soon":                       0xec4f,
	"media-folder":                             0xec51,
	"media-icon-add-file":                      0xec52,
	"media-icon-add-photo":                     0xec53,
	"media-stroke-menu":                        0xec54,
	"media-success-circle":                     0xec55,
	"MediaFolder_24_Line":                      0xec57,
	"Mention_24_Line":                          0xec58,
	"mention-no-bg":                            0xec59,
	"Message_28_Filled":                        0xec5a,
	"Message_28_Line":                          0xec5b,
	"Message_32_Filled":                        0xec5c,
	"Message_32_Line":                          0xec5d,
	"Messages_24_Line":                         0xec5e,
	"Mic_24_Filled":                            0xec5f,
	"Mic_24_Line":                              0xec60,
	"Mic-off_24_Filled":                        0xec61,
	"Minimize_24_Line":                         0xec62,
	"Minus_24_Line":                            0xec63,
	"Miss-Call":                                0xec64,
	"mobile-sync-db-error":                     0xec65,
	"More_24_Line":                             0xec66,
	"MoreH_24_Line":                            0xec67,
	"MoreV_24_Line":                            0xec68,
	"Multicheck_24_Line":                       0xec69,
	"multiselect_checkbox_hover":               0xec6a,
	"multiselect-stroke-checkbox":              0xec6b,
	"mute-outline":                             0xec6c,
	"muted-outline":                            0xec6d,
	"MyDocs_24_Filled":                         0xec6e,
	"MyDocs_24_Line":                           0xec6f,
	"MyDocument_Ava":                           0xec70,
	"N":                                        0xec72,
	"N_24_Line":                                0xec71,
	"Namecard_24_Line":                         0xec73,
	"Notif_Off_24_Filled":                      0xec74,
	"Notif_Off_24_Line":                        0xec75,
	"Notif_On_24_Filled":                       0xec76,
	"Notif_On_24_Line":                         0xec77,
	"NotiOutline":                              0xec78,
	"NotiSolid":                                0xec79,
	"notitab-24-act":                           0xec7a,
	"notitab-24-inact":                         0xec7b,
	"num1":                                     0xec7c,
	"num2":                                     0xec7d,
	"num3":                                     0xec7e,
	"num4":                                     0xec7f,
	"num5":                                     0xec80,
	"num5plus":                                 0xec81,
	"Number-list_24_Line":                      0xec82,
	"numN":                                     0xec83,
	"on-cloud":                                 0xec84,
	"outline-add-list":                         0xec85,
	"outline-add-member":                       0xec87,
	"outline-add-member-2":                     0xec86,
	"outline-add-new-contact":                  0xec89,
	"outline-add-new-contact-2":                0xec88,
	"outline-add-tags":                         0xec8a,
	"outline-announce":                         0xec8b,
	"outline-ask":                              0xec8c,
	"outline-bookmark":                         0xec8d,
	"outline-calendar":                         0xec8e,
	"outline-call":                             0xec90,
	"outline-call-info":                        0xec8f,
	"outline-clock":                            0xec91,
	"outline-contact":                          0xec92,
	"outline-copy":                             0xec93,
	"outline-create-group":                     0xec94,
	"outline-date":                             0xec95,
	"outline-disconnect":                       0xec96,
	"outline-download":                         0xec97,
	"outline-folder":                           0xec98,
	"outline-google-drive":                     0xec99,
	"outline-info":                             0xec9a,
	"outline-language":                         0xec9b,
	"outline-menu":                             0xec9d,
	"outline-menu-2":                           0xec9c,
	"outline-message":                          0xec9e,
	"outline-multi-message":                    0xec9f,
	"outline-new-text-file":                    0xeca0,
	"outline-noted":                            0xeca1,
	"outline-phone":                            0xeca2,
	"outline-pin":                              0xeca3,
	"outline-plus":                             0xeca4,
	"outline-poll":                             0xeca5,
	"outline-product":                          0xeca6,
	"outline-recall":                           0xeca7,
	"outline-reload":                           0xeca8,
	"outline-reminder":                         0xeca9,
	"outline-reply":                            0xecaa,
	"outline-right-bar":                        0xecac,
	"outline-right-bar-active":                 0xecab,
	"outline-screenshot":                       0xecad,
	"outline-search":                           0xecae,
	"outline-settings":                         0xecaf,
	"outline-share":                            0xecb0,
	"outline-storage":                          0xecb1,
	"outline-tag":                              0xecb2,
	"outline-text-file":                        0xecb3,
	"outline-tools":                            0xecb4,
	"outline-tranfer":                          0xecb5,
	"outline-trash":                            0xecb6,
	"outline-un-pin":                           0xecb7,
	"outline-uploader":                         0xecb8,
	"outline-video":                            0xecb9,
	"package-download":                         0xecba,
	"paperclip":                                0xecbb,
	"PartialQuote_24_Filled":                   0xecbc,
	"PartialQuote_24_Line":                     0xecbd,
	"pause":                                    0xecc0,
	"Pause_24_Filled":                          0xecbe,
	"Pause_Circle_24_Filled":                   0xecbf,
	"PauseBtn_24_Filled":                       0xecc1,
	"PauseCircle_24_Line":                      0xecc2,
	"Photo_16_Filled":                          0xecc3,
	"Photo_16_Line":                            0xecc4,
	"Photo_24_Filled":                          0xecc5,
	"Photo_24_Line":                            0xecc6,
	"photo-undo":                               0xecc7,
	"PhotoFailed_24_Filled":                    0xecc8,
	"PhotoFailed_24_Line":                      0xecc9,
	"pie-chart":                                0xecca,
	"pin":                                      0xecce,
	"Pin_24_Filled":                            0xeccb,
	"Pin_24_Line":                              0xeccc,
	"pin-outline":                              0xeccd,
	"pinchat-icon-delete":                      0xeccf,
	"pinchat-icon-pin":                         0xecd0,
	"play":                                     0xecd3,
	"Play_24_Filled":                           0xecd1,
	"Play-Circle-Opacity":                      0xecd2,
	"PlayBtn_24_Filled":                        0xecd4,
	"PlayCircle_24_Filled":                     0xecd5,
	"PlayCircle_24_Line":                       0xecd6,
	"Plus_24_Line":                             0xecd7,
	"plus_circle":                              0xecd8,
	"Poll_24_Filled":                           0xecd9,
	"Poll_24_Line":                             0xecda,
	"Privacy_20_Line":                          0xecdb,
	"Privacy_24_Line":                          0xecdc,
	"profile-icon-block":                       0xecde,
	"profile-icon-block-avatar":                0xecdd,
	"profile-icon-contact":                     0xecdf,
	"profile-icon-delete":                      0xece0,
	"profile-icon-edit":                        0xece2,
	"profile-icon-edit-alias":                  0xece1,
	"profile-icon-share":                       0xece3,
	"profile-icon-unblock":                     0xece4,
	"Proxy_24_Line":                            0xece5,
	"qr_code_20":                               0xece6,
	"qrcode-icon":                              0xece7,
	"QuarterSpinner_24_Filled":                 0xece8,
	"quick-message-tab":                        0xece9,
	"Quick-msg":                                0xecea,
	"quick-reply-flash":                        0xeceb,
	"Quickmsg_24_Line":                         0xecec,
	"Quote_24_Filled":                          0xeced,
	"Quote_24_Line":                            0xecee,
	"quote-right":                              0xecef,
	"Radio_24_Round":                           0xecf0,
	"radio-checked":                            0xecf1,
	"radio-disabled":                           0xecf2,
	"radio-unchecked":                          0xecf3,
	"Rage_24_emoji":                            0xecf4,
	"rating-icon-selected":                     0xecf5,
	"rating-icon-unselected":                   0xecf6,
	"Recall_24_Line":                           0xecf7,
	"red_dot":                                  0xecf8,
	"red-dot-unread-mark":                      0xecf9,
	"Reddot_16_4":                              0xecfa,
	"Reddot_16_8":                              0xecfb,
	"Reddot_24_8":                              0xecfc,
	"redo":                                     0xecfe,
	"Redo_24_Line":                             0xecfd,
	"reload":                                   0xecff,
	"Remind-msg_24_Filled":                     0xed00,
	"Remind-msg_24_Line":                       0xed01,
	"Reminder_24_Filled":                       0xed02,
	"Reminder_24_Line":                         0xed03,
	"reminder-icon":                            0xed04,
	"remove-drag":                              0xed05,
	"repeat-reminder-icon":                     0xed06,
	"ReplayBtn_24_Filled":                      0xed07,
	"report-user":                              0xed08,
	"retry":                                    0xed0b,
	"Retry_16_Line":                            0xed09,
	"Retry_24_Line":                            0xed0a,
	"rewind-double-arrows-angles":              0xed0c,
	"rotate-left":                              0xed0d,
	"rotate-right":                             0xed0e,
	"Rotation_24_Line":                         0xed0f,
	"ScanText_24_Line":                         0xed10,
	"Screenshot_24_Line":                       0xed11,
	"Screenshot_28_Line":                       0xed12,
	"Screenshot_32_Line":                       0xed13,
	"Screenshot-Z_24_Line":                     0xed14,
	"ScreenshotZ_28_Line":                      0xed15,
	"search":                                   0xed1d,
	"Search_24_Line":                           0xed16,
	"search-media-icon-date":                   0xed17,
	"search-media-icon-excel":                  0xed18,
	"search-media-icon-file":                   0xed19,
	"search-media-icon-pdf":                    0xed1a,
	"search-media-icon-powerpoint":             0xed1b,
	"search-media-icon-word":                   0xed1c,
	"Security_24_Line":                         0xed1e,
	"Sent-msg_24_Line":                         0xed1f,
	"Setting_20_Filled":                        0xed20,
	"Setting_20_Line":                          0xed21,
	"Setting_24_Filled":                        0xed22,
	"Setting_24_Line":                          0xed23,
	"Setting_28_Filled":                        0xed24,
	"Setting_28_Line":                          0xed25,
	"Setting_32_Filled":                        0xed26,
	"Setting_32_Line":                          0xed27,
	"Share_20_Filled":                          0xed28,
	"Share_20_Line":                            0xed29,
	"Share_24_Filled":                          0xed2a,
	"Share_24_Line":                            0xed2b,
	"share-photoview":                          0xed2c,
	"ShareX_24_Line":                           0xed2d,
	"shop-selected":                            0xed2e,
	"Sidebar_24_Filled":                        0xed2f,
	"Sidebar_24_Line":                          0xed30,
	"sidebar-icon-alias":                       0xed31,
	"sidebar-icon-file":                        0xed32,
	"sidebar-icon-link":                        0xed33,
	"sidebar-icon-sendtome":                    0xed34,
	"sidebar-icon-setting":                     0xed35,
	"sidebar-icon-share":                       0xed36,
	"sidebar-icon-star-hover":                  0xed37,
	"sidebar-member-icon-add":                  0xed38,
	"sidebar-screenshot":                       0xed39,
	"size":                                     0xed3a,
	"Smile_24_emoji":                           0xed3b,
	"smile-o":                                  0xed3c,
	"solid_oa_tick":                            0xed3d,
	"solid-alert":                              0xed3e,
	"solid-bold":                               0xed3f,
	"solid-bullet":                             0xed40,
	"solid-checked":                            0xed41,
	"solid-clear-formatting":                   0xed42,
	"solid-close":                              0xed43,
	"solid-collapse":                           0xed44,
	"solid-dec-indent":                         0xed45,
	"solid-down":                               0xed47,
	"solid-down-1":                             0xed46,
	"solid-edit":                               0xed49,
	"solid-edit-2":                             0xed48,
	"solid-editor":                             0xed4a,
	"solid-expand":                             0xed4b,
	"solid-files":                              0xed4c,
	"solid-folder":                             0xed4d,
	"solid-font-color":                         0xed4e,
	"solid-font-size":                          0xed4f,
	"solid-icon-bell-1":                        0xed50,
	"solid-important":                          0xed51,
	"solid-inc-indent":                         0xed52,
	"solid-info":                               0xed53,
	"solid-italic":                             0xed54,
	"solid-left":                               0xed56,
	"solid-left-1":                             0xed55,
	"solid-more":                               0xed57,
	"solid-numbering":                          0xed58,
	"solid-product":                            0xed59,
	"solid-redo":                               0xed5a,
	"solid-reply":                              0xed5b,
	"solid-right":                              0xed5d,
	"solid-right-1":                            0xed5c,
	"solid-strikethrough":                      0xed5e,
	"solid-sucess":                             0xed5f,
	"solid-tag":                                0xed60,
	"solid-underline":                          0xed61,
	"solid-undo":                               0xed62,
	"solid-up":                                 0xed64,
	"solid-up-1":                               0xed63,
	"sort-kb":                                  0xed65,
	"sort-sticker":                             0xed66,
	"Speaker_s1_24_Filled":                     0xed67,
	"Speaker_s2_24_Filled":                     0xed68,
	"SpeakerOff_24_Filled":                     0xed69,
	"sq-checkbox-checked":                      0xed6a,
	"sq-checkbox-disabled":                     0xed6b,
	"sq-checkbox-indeterminate":                0xed6c,
	"sq-checkbox-remove":                       0xed6d,
	"sq-checkbox-unchecked":                    0xed6e,
	"Star_16_Filled":                           0xed6f,
	"Star_16_Line":                             0xed70,
	"Star_20_Filled":                           0xed71,
	"Star_20_Line":                             0xed72,
	"Star_24_Filled":                           0xed73,
	"Star_24_Line":                             0xed74,
	"Sticker_24_Filled":                        0xed75,
	"Sticker_24_Line":                          0xed76,
	"Stop_24_Filled":                           0xed77,
	"StopCircle_24_Filled":                     0xed78,
	"StopCircle_24_Line":                       0xed79,
	"Stopwatch_16_Line":                        0xed7a,
	"Stopwatch_24_Line":                        0xed7b,
	"Storage_16_Line":                          0xed7c,
	"Storage_20_Line":                          0xed7d,
	"Storage_24_Line":                          0xed7e,
	"stranger":                                 0xed81,
	"Stranger_24_Filled":                       0xed7f,
	"Stranger_24_Line":                         0xed80,
	"Strikethrough_24_Line":                    0xed82,
	"success-24":                               0xed83,
	"success-40":                               0xed84,
	"summary-bar-chart-2":                      0xed85,
	"summary-file":                             0xed86,
	"summary-image":                            0xed87,
	"summary-mention":                          0xed88,
	"summary-message":                          0xed89,
	"summary-namecard":                         0xed8a,
	"summary-notice":                           0xed8b,
	"Surprised_24_emoji":                       0xed8c,
	"Sync_Round_24_Line":                       0xed8d,
	"sync-done":                                0xed8e,
	"sync-download-1":                          0xed8f,
	"sync-download-2":                          0xed90,
	"sync-download-success":                    0xed91,
	"sync-failed":                              0xed92,
	"sync-icon":                                0xed93,
	"sync-interrupt":                           0xed94,
	"sync-phonedb":                             0xed95,
	"SyncFailed_24_Line":                       0xed96,
	"tab-contact":                              0xed98,
	"tab-contact-act":                          0xed97,
	"tab-icon-file-selected":                   0xed99,
	"tab-icon-folder":                          0xed9a,
	"tab-icon-more":                            0xed9c,
	"tab-icon-more-selected":                   0xed9b,
	"tab-icon-setting":                         0xed9d,
	"tab-msg":                                  0xed9f,
	"tab-msg-act":                              0xed9e,
	"tab-setting":                              0xeda0,
	"tab-todo-act":                             0xeda1,
	"Tag_24_Filled":                            0xeda2,
	"Tag_24_Line":                              0xeda3,
	"tag-new-24":                               0xeda4,
	"Task_24_Line":                             0xeda5,
	"Tertiary":                                 0xeda6,
	"text-color":                               0xeda7,
	"textbox-icon-clear":                       0xeda8,
	"Textcolor_24_Line":                        0xeda9,
	"TextDoc_24_Filled":                        0xedaa,
	"TextDoc_24_Line":                          0xedab,
	"TextFormat_24_Line":                       0xedac,
	"Theme_24_Line":                            0xedad,
	"ThumbSticker_24_Filled":                   0xedae,
	"ThumbSticker_24_Line":                     0xedaf,
	"time-reminder-icon":                       0xedb0,
	"time-todo":                                0xedb1,
	"TimeSync_24_Line":                         0xedb2,
	"Titlecase_24_Line":                        0xedb3,
	"Todo_24_Filled":                           0xedb4,
	"Todo_24_Line":                             0xedb5,
	"Todo_28_Filled":                           0xedb6,
	"Todo_28_Line":                             0xedb7,
	"Todo_32_Filled":                           0xedb8,
	"Todo_32_Line":                             0xedb9,
	"todo-clock":                               0xedba,
	"todo-floatmenu":                           0xedbb,
	"todo-maintab":                             0xedbd,
	"todo-maintab-act":                         0xedbc,
	"todo-search":                              0xedbe,
	"toggle-checked-24":                        0xedbf,
	"toggle-checked-32":                        0xedc0,
	"toggle-unchecked-24":                      0xedc1,
	"toggle-unchecked-32":                      0xedc2,
	"tongket-icon":                             0xedc3,
	"Tool_16_Filled":                           0xedc4,
	"Tool_16_Line":                             0xedc5,
	"Tool_20_Filled":                           0xedc6,
	"Tool_20_Line":                             0xedc7,
	"Tool_24_Filled":                           0xedc8,
	"Tool_24_Line":                             0xedc9,
	"Transfer_24_Filled":                       0xedca,
	"TransferOutline":                          0xedcb,
	"TransferSolid":                            0xedcc,
	"Translate_24_Line":                        0xedcd,
	"Trash_16_Filled":                          0xedce,
	"Trash_16_Line":                            0xedcf,
	"Trash_24_Filled":                          0xedd0,
	"Trash_24_Line":                            0xedd1,
	"TriangleWarning_24_Filled":                0xedd2,
	"truyenfile":                               0xedd3,
	"un-pin-outline":                           0xedd4,
	"Uncheck_24_Round":                         0xedd5,
	"Uncheck_24_Square":                        0xedd7,
	"Uncheck_24_Square_filled":                 0xedd6,
	"uncheck-circle":                           0xedd8,
	"uncheckbox-square":                        0xedd9,
	"Uncloud_24_Filled":                        0xedda,
	"Uncloud_24_Line":                          0xeddb,
	"underline":                                0xeddd,
	"Underline_24_Line":                        0xeddc,
	"undo":                                     0xeddf,
	"Undo_24_Line":                             0xedde,
	"unhide-chat":                              0xede0,
	"Unlock_24_Line":                           0xede1,
	"Unpin_24_Filled":                          0xede2,
	"Unpin_24_Line":                            0xede3,
	"upgrade-account":                          0xede4,
	"urgent":                                   0xede5,
	"User_16_Filled":                           0xede6,
	"User_16_Line":                             0xede7,
	"User_20_Filled":                           0xede8,
	"User_20_Line":                             0xede9,
	"User_24_Filled":                           0xedea,
	"User_24_Line":                             0xedeb,
	"User_Switch":                              0xedec,
	"Utility_24_Line":                          0xeded,
	"Verified_24_Filled":                       0xedee,
	"Verify_24_Line":                           0xedef,
	"Video":                                    0xedf5,
	"Video_24_Filled":                          0xedf0,
	"Video_24_Line":                            0xedf1,
	"Video_Expired_32":                         0xedf2,
	"video-meeting":                            0xedf3,
	"video-undo":                               0xedf4,
	"videocall_btn_end":                        0xedf6,
	"videocall_minimize":                       0xedf7,
	"videocall_popup_btn_answer":               0xedf8,
	"videocall_signal_bad":                     0xedf9,
	"videocall_signal_normal":                  0xedfa,
	"videocall_signal_strong":                  0xedfb,
	"videocall_sound_off":                      0xedfc,
	"videocall_sound_on":                       0xedfd,
	"videocall_video_off":                      0xedfe,
	"videocall_video_on":                       0xedff,
	"VideoFailed_24_Filled":                    0xee00,
	"VideoFailed_24_Line":                      0xee01,
	"VoiceToText_24_Line":                      0xee02,
	"VoiceToText_PR_24_Line":                   0xee03,
	"volume-off":                               0xee04,
	"volume-on":                                0xee05,
	"Warning_24_Line":                          0xee06,
	"Warning_Circle_24_Filled":                 0xee07,
	"Warning_Circle_24_Line":                   0xee08,
	"Warning_Triangle_24_Line":                 0xee09,
	"warning-24":                               0xee0a,
	"warning-40":                               0xee0b,
	"warning-lock-send-message":                0xee0c,
	"Wavesound":                                0xee0d,
	"Window_24_Line":                           0xee0e,
	"zalo-alert":                               0xee0f,
	"Zavi_28_Filled":                           0xee10,
	"Zavi_28_Line":                             0xee11,
	"Zavi_32_Filled":                           0xee12,
	"Zavi_32_Line":                             0xee13,
	"zCloud_24_Filled":                         0xee14,
	"zCloud_24_Line":                           0xee15,
	"zoom-in":                                  0xee16,
	"zoom-reset":                               0xee17,
	"Zoomin_24_Line":                           0xee18,
	"ZoomOriginal_24_Line":                     0xee19,
	"ZoomOut_24_Line":                          0xee1a,
}
