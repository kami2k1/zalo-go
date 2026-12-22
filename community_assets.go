package main

import "strings"

// Use a locally imported face when available. Resolve fonts once for the
// software renderer, DirectWrite and notification windows alike.
func init() {
	const prefix = "fonts/BeVietnamPro-"
	defaults := [...]string{
		prefix + "Regular.ttf", prefix + "SemiBold.ttf", "fonts/MaterialIcons-Regular.ttf",
		prefix + "Regular.ttf", prefix + "SemiBold.ttf", prefix + "Bold.ttf",
		prefix + "Light.ttf", prefix + "Light.ttf",
	}
	for slot, name := range fontFiles {
		if f, err := files.Open("assets/" + name); err == nil {
			f.Close()
			continue
		}
		fontFiles[slot] = defaults[slot]
	}
	if fontFiles[2] != defaults[2] {
		return
	}
	for name := range icons {
		icons[name] = materialIcon(name)
	}
}

// Match specific actions (for example, mic off) before their shorter names.
// Codepoints come from the Material Icons version listed in assets/fonts.
var materialAliases = [...]struct {
	glyph   rune
	aliases string
}{
	{0xf114, "rightbar"},       // view_sidebar
	{0xf22e, "namecard ecard"}, // contact_page
	{0xe165, "textformat"},     // text_format
	{0xe870, "bankcard"},       // credit_card
	{0xe3c2, "screenshot"},     // crop_free
	{0xe0b1, "videocallbtnend callend rejectcall callreject hangup"},               // call_end
	{0xe0b0, "videocallpopupbtnanswer answercall"},                                 // call
	{0xe04f, "soundoff speakeroff volumeoff"},                                      // volume_off
	{0xe050, "soundon speaker volume"},                                             // volume_up
	{0xe04c, "videooff cameraoff videocamoff"},                                     // videocam_off
	{0xe04b, "videoon videocam videocallvideo outlinevideo"},                       // videocam
	{0xe0b4, "misscall callmissed"},                                                // call_missed
	{0xe0b5, "callincoming"},                                                       // call_received
	{0xe0b2, "calloutgoing"},                                                       // call_made
	{0xe931, "minus minimize"},                                                     // minimize
	{0xe3c6, "maximize"},                                                           // crop_square
	{0xe1c8, "videocallsignal network"},                                            // signal_cellular_4_bar
	{0xe1da, "connectionlost disconnected"},                                        // signal_wifi_off
	{0xe02b, "micoff mutedmic"},                                                    // mic_off
	{0xe029, "mic24 microphone voicecall voicemsg"},                                // mic
	{0xe7f6, "bellslash notificationoff mutenoti mutedoutline muteoutline unmute"}, // notifications_off
	{0xe7f7, "reminder alarm"},                                                     // notifications_active
	{0xe7f4, "notification bell"},                                                  // notifications
	{0xe0cd, "call phone"},                                                         // phone
	{0xe04e, "mute"},                                                               // volume_mute
	{0xe835, "checkboxempty checkboxunchecked checkboxnormal"},                     // check_box_outline_blank
	{0xe834, "checkboxchecked checkboxselected"},                                   // check_box
	{0xe836, "radiounchecked checkboxcirclenormal"},                                // radio_button_unchecked
	{0xe837, "radiochecked checkboxcircleselected"},                                // radio_button_checked
	{0xe877, "duocheck readall"},                                                   // done_all
	{0xe86c, "checkcircle verified"},                                               // check_circle
	{0xe5ca, "check"},                                                              // check
	{0xe5cd, "close dismiss cancel clear"},                                         // close
	{0xe92e, "trash delete"},                                                       // delete_outline
	{0xe5cb, "chevronleft caretleft"},                                              // chevron_left
	{0xe5cc, "chevronright caretright"},                                            // chevron_right
	{0xe5ce, "chevronup caretup collapse"},                                         // expand_less
	{0xe5cf, "chevrondown caretdown expand"},                                       // expand_more
	{0xe5c4, "arrowleft solidleft outlineleft backbtn"},                            // arrow_back
	{0xe5c8, "arrowright solidright outlineright"},                                 // arrow_forward
	{0xe5db, "arrowdown soliddown outlinedown"},                                    // arrow_downward
	{0xe5d8, "arrowup solidup outlineup"},                                          // arrow_upward
	{0xe038, "playcircle"},                                                         // play_circle_filled
	{0xe042, "replay retry"},                                                       // replay
	{0xe034, "pause"},                                                              // pause
	{0xe037, "play"},                                                               // play_arrow
	{0xe047, "stop"},                                                               // stop
	{0xe412, "camera takephoto"},                                                   // photo_camera
	{0xe3ad, "photofailed mediaexpired"},                                           // broken_image
	{0xe43e, "addphoto"},                                                           // add_photo_alternate
	{0xe410, "photo gallery image"},                                                // photo
	{0xe04a, "video movie"},                                                        // video_library
	{0xe0e2, "screenshare sharescreen"},                                            // screen_share
	{0xf056, "capture screencap"},                                                  // screenshot
	{0xe2c3, "cloudupload"},                                                        // cloud_upload
	{0xe2c0, "clouddownload"},                                                      // cloud_download
	{0xe2c1, "cloudoff"},                                                           // cloud_off
	{0xe2bd, "cloud backup"},                                                       // cloud
	{0xe2c4, "download"},                                                           // file_download
	{0xe2c6, "upload"},                                                             // file_upload
	{0xe14d, "copy duplicate"},                                                     // content_copy
	{0xe166, "undo recall"},                                                        // undo
	{0xe15a, "redo"},                                                               // redo
	{0xf10d, "pin unpin"},                                                          // push_pin
	{0xe889, "history"},                                                            // history
	{0xe627, "sync refresh"},                                                       // sync
	{0xef6b, "qrcode"},                                                             // qr_code
	{0xf206, "scan"},                                                               // qr_code_scanner
	{0xe7fe, "addmember adduser addfriend addnewcontact friendreq"},                // person_add
	{0xe7f0, "creategroup communitycreate addgroup"},                               // group_add
	{0xf233, "community"},                                                          // groups
	{0xe7ef, "group members nhomchung"},                                            // group
	{0xe0ba, "tabcontact contact friendlist"},                                      // contacts
	{0xe7fd, "user member stranger account friend profile"},                        // person
	{0xe85e, "admin"},                                                              // assignment_ind
	{0xea23, "crown"},                                                              // emoji_events
	{0xe0bf, "tabmsgact message28filled"},                                          // forum
	{0xe0cb, "tabmsg message28line"},                                               // chat_bubble_outline
	{0xef6c, "quickreply autoreply quickmsg"},                                      // quickreply
	{0xe15e, "reply"},                                                              // reply
	{0xe154, "forward"},                                                            // forward
	{0xe163, "send"},                                                               // send
	{0xe0e6, "mention"},                                                            // alternate_email
	{0xe226, "attach"},                                                             // attach_file
	{0xea22, "emoji smile emoticon"},                                               // emoji_emotions
	{0xf1fc, "sticker"},                                                            // sticky_note_2
	{0xe908, "gif"},                                                                // gif
	{0xe801, "poll"},                                                               // poll
	{0xe244, "quote"},                                                              // format_quote
	{0xe245, "rtf formattext"},                                                     // format_size
	{0xe238, "bold"},                                                               // format_bold
	{0xe23f, "italic"},                                                             // format_italic
	{0xe249, "underline"},                                                          // format_underlined
	{0xe246, "strike"},                                                             // format_strikethrough
	{0xe250, "link"},                                                               // insert_link
	{0xe14f, "paste"},                                                              // content_paste
	{0xe2c7, "folder"},                                                             // folder
	{0xf1c6, "textfile textdoc"},                                                   // text_snippet
	{0xe24d, "file document"},                                                      // insert_drive_file
	{0xe3c9, "edit write pencil"},                                                  // edit
	{0xe87d, "heart love"},                                                         // favorite
	{0xe8dc, "like"},                                                               // thumb_up
	{0xe838, "star favorite important"},                                            // star
	{0xe866, "bookmark saved"},                                                     // bookmark
	{0xe856, "addtodo"},                                                            // alarm_add
	{0xe6b1, "todo task checklist"},                                                // checklist
	{0xe878, "calendar schedule"},                                                  // event
	{0xe192, "clock expired time"},                                                 // access_time
	{0xf05b, "tag label"},                                                          // sell
	{0xe896, "list"},                                                               // list
	{0xe9b0, "grid"},                                                               // grid_view
	{0xe145, "add plus create"},                                                    // add
	{0xe15b, "remove"},                                                             // remove
	{0xe612, "block banned"},                                                       // do_not_disturb
	{0xe898, "unlock"},                                                             // lock_open
	{0xe897, "lock privacy e2ee"},                                                  // lock
	{0xe8f5, "eyeoff hidden hide"},                                                 // visibility_off
	{0xe8f4, "eyeon view show"},                                                    // visibility
	{0xe0c8, "location map"},                                                       // location_on
	{0xe8b6, "search find"},                                                        // search
	{0xe8b8, "setting config"},                                                     // settings
	{0xe152, "filter sort"},                                                        // filter_list
	{0xe1db, "storage disk"},                                                       // storage
	{0xe8e2, "translate"},                                                          // translate
	{0xe894, "language global"},                                                    // language
	{0xe80d, "share"},                                                              // share
	{0xeb3f, "biztool business"},                                                   // business_center
	{0xe1a1, "product catalog"},                                                    // inventory_2
	{0xe84f, "bank"},                                                               // account_balance
	{0xe8a1, "payment"},                                                            // payment
	{0xe9ba, "exit logout signout"},                                                // logout
	{0xe89e, "window popout openinnew"},                                            // open_in_new
	{0xe8fd, "help ask question"},                                                  // help_outline
	{0xf083, "warning alert"},                                                      // warning_amber
	{0xe88f, "info detail"},                                                        // info_outline
	{0xe0b7, "chat message msg"},                                                   // chat
	{0xe5d3, "moreh"},                                                              // more_horiz
	{0xe5d4, "more menu"},                                                          // more_vert
}

func materialIcon(name string) rune {
	key := strings.ToLower(name)
	key = strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", "")
	for _, row := range materialAliases {
		terms := row.aliases
		for terms != "" {
			var term string
			term, terms, _ = strings.Cut(terms, " ")
			if strings.Contains(key, term) {
				return row.glyph
			}
		}
	}
	return 0xe5d3 // more_horiz
}
