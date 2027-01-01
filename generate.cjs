// Run from the checked-out zalo-go directory. Nothing from the web client runs.
// Deterministically extracts all colors, alpha/shadow tokens, layout metrics,
// typography scale, icon font codepoints, label/RTF/avatar/call palettes,
// official SVG/PNG assets, and fonts directly from ../app/resources/upstream-ui/pc-dist.
const fs = require('node:fs'), path = require('node:path')
const app = path.resolve('../app'), pc = path.join(app, 'resources/upstream-ui/pc-dist')
const postcss = require(path.join(app, 'node_modules/postcss'))

const mainCSSFile = fs.readdirSync(pc).find(f => /^compact-app-pc\..*\.css$/.test(f))
const loginCSSFile = fs.readdirSync(pc).find(f => /^login-startup\..*\.css$/.test(f))
const mainJSFile = fs.readdirSync(pc).find(f => /^compact-app-pc\..*\.js$/.test(f))
if (!mainCSSFile || !loginCSSFile || !mainJSFile) {
  throw Error('Missing pc-dist bundles: ' + JSON.stringify({ mainCSSFile, loginCSSFile, mainJSFile }))
}

const mainCSS = postcss.parse(fs.readFileSync(path.join(pc, mainCSSFile), 'utf8'))
const loginCSS = postcss.parse(fs.readFileSync(path.join(pc, loginCSSFile), 'utf8'))
const mainJS = fs.readFileSync(path.join(pc, mainJSFile), 'utf8')
const winMgrTS = fs.readFileSync(path.join(app, 'src/main/upstream-handlers/windowing/window-manager.ts'), 'utf8')
const auxWinTS = fs.readFileSync(path.join(app, 'src/main/upstream-handlers/windowing/auxiliary-windows.ts'), 'utf8')

function extractTSInt(src, name) {
  const m = src.match(new RegExp('\\b' + name + '\\s*[:=]\\s*(\\d+)'))
  if (!m) throw Error('Missing TS window constant: ' + name)
  return parseInt(m[1], 10)
}

const mainSelectors = new Set([
  'body', '#sidebarNav.compact-mode.show-chat', '#contact-search', '#contact-search-input',
  '#contact-search .action-btn', '#contact-search .action-btn>i',
  '.leftbar-tab', '.leftbar-tab .internal-icon', '.leftbar-tab .mmi-icon-wr', '.leftbar-unread', '.leftbar-unread-badge',
  '.nav__tabs__zalo', '.titlebar',
  '.tab-main.small', '.tab-main .tab-indicator', '.msg-filters-bar.ver3 .conv-tab', '.msg-filters-bar.ver3 .dd-lbl',
  '.conv-item', '.conv-item:hover', '.conv-item.selected', '.conv-item-title__name', '.conv-item-body__main',
  '#conv-skeleton .sk-item', '.conv-item:hover .conv-action__menu',
  'header', '.header-title', '.header-title-v2', '.header-btn',
  '.chat-item', '.card', '.card.me', '.chat-date>span', '.bubble-message-status', '.bubble-message-time',
  '.seen-msg-stt__avt', '.message-reaction-container-v2 .reacts-list', '.message-reaction-container-v2 .msg-reaction-icon.react-icon span',
  '.reacts-list', '.chat-message__actions',
  '.quote-banner', '.quote-line', '.quote-banner-thumb', '.chat-box-input .quote-banner',
  '.chat-box-bar', '#ztoolbar.chat-input-v2', '.chat-input-container', '.chat-input-container .chat-input-scrollable',
  '.chat-input-container.--rtf-mode.--rtf-mini-mode', '.rtf-tools-v2 .rtf-tool-button.z--btn--v2.icon-only.medium',
  '.rtf-tools-v2 .rtf-tool-button.z--btn--v2.icon-only.medium>.pre', '.rich-input',
  '.zmenu-body', '.zmenu-body.has-submenu', '.zmenu-body.content-only', '.zmenu-item', '.zmenu-item.lg', '.zmenu-item.subtitle',
  '.zmenu-item>.menu-icon', '.zmenu-item>.menu-icon.left', '.zmenu-separator',
  '.zl-modal__dialog', '.zl-modal__dialog__header', '.zl-modal__dialog-body::-webkit-scrollbar', '.zl-modal__dialog-body::-webkit-scrollbar-thumb',
  '.z--btn--v2', '.z--btn--v2.small', '.z--btn--v2.medium', '.z--btn--v2.large',
  '.toast', '.toast-v2 .toast-content',
  '.z-noti-badge.--dot.--small', '.z-noti-badge.--dot.--big', '.z-noti-badge.--counter.--small', '.z-noti-badge.--counter.--big',
  '.chat-info__header', '.chat-info-general__item', '.chat-info-general__item.-line-2',
  '.chat-info-general__section__header', '.chat-info-general__section--border', '.header-info__tool__button',
  '.media-store-preview-item',
  '.zavatar.zavatar-xxs', '.zavatar.zavatar-xs', '.zavatar.zavatar-s', '.zavatar.zavatar-m',
  '.zavatar.zavatar-l', '.zavatar.zavatar-xl', '.zavatar.zavatar-xxl', '.zavatar.zavatar-xxll', '.zavatar.zavatar-xxxl',
  '.mention-popover', '.mention-popover__item', '.sticker-selector', '.sticker-selector__menu',
  '.sticker-selector__content__item', '.emoji-tabs',
  '.setting-menu', '.setting-menu__header', '.setting-menu__item',
  '.contact-tab-v2>.menu-contact>.menu-item', '.contact-pages.page-container .contact-item-v2-wrapper',
  '.contact-pages.page-container .contact-item-v2-alpha__section',
  '.app-lock__container', '.image-show-content-layout', '.image-show__bottom', '.image-show__thumb', '.image-show__btn__inside',
  '.image-caption-layout.media-viewer .media-viewer__header',
  '.card.card--file', '.card.card--oa', '.card--link-img', '.group-poll-message-v3>.poll-detail',
  '.reminder-info-v2', '.reminder-info-v2__one',
  '.call-msg', '.call-message', '.voice-message-normal', '.location-message__container', '.contact-card__container', '.label-color',
  '.typography--variant-h1', '.typography--variant-h2', '.typography--variant-h3', '.typography--variant-h4',
  '.typography--variant-chatTitle', '.typography--variant-body', '.typography--variant-footnote'
])

const loginSelectors = new Set([
  '.login-title-bar', '.login-title-bar__close-icon', '.login-title-bar__hide-icon',
  '.login-qr-page', '.login-qr-page .title', '.login-qr-page .instructions',
  '.login-qr__frame-qr', '.login-qr__frame-qr .mask',
  '#qrcode-container', '#qrcode-container.qr-v2', '#qrcode-img.qr-v2',
  '.qr-ava-overlay>.qr-ava', '.qrcode-expired .qr-reload-container', '.sign-in-logo',
  '.screen-old-app .screen-old-app__logo', '.login-error-message'
])

const rules = {}, loginRules = {}, light = {}, dark = {}, icons = {}
mainCSS.walkRules(r => {
  if (r.parent && r.parent.type === 'atrule') return
  for (const s of r.selectors) {
    const icon = s.match(/^\.fa-([\w-]+):after$/)
    if (icon) {
      const v = r.nodes.find(d => d.prop === 'content')?.value.match(/\\([0-9a-f]{4})/i)
      if (v) icons[icon[1]] = parseInt(v[1], 16)
      continue
    }
    const spaceIcon = s.match(/^\.fa-([\w-]+\s+[\w-]+):after$/)
    if (spaceIcon) {
      const v = r.nodes.find(d => d.prop === 'content')?.value.match(/\\([0-9a-f]{4})/i)
      if (v) icons[spaceIcon[1].replace(/\s+/g, '_')] = parseInt(v[1], 16)
      continue
    }
    const dest = s === ':root' || s === ':root .light' ? light : s === ':root .dark' ? dark : mainSelectors.has(s) ? (rules[s] ??= {}) : null
    if (dest) for (const d of r.nodes) if (d.type === 'decl') dest[d.prop] = d.value
  }
})

loginCSS.walkRules(r => {
  if (r.parent && r.parent.type === 'atrule') return
  for (const s of r.selectors) {
    if (loginSelectors.has(s)) {
      const dest = (loginRules[s] ??= {})
      for (const d of r.nodes) if (d.type === 'decl') dest[d.prop] = d.value
    }
  }
})

function pxFrom(table, sel, prop, idx = 0) {
  const raw = table[sel]?.[prop]
  if (!raw) throw Error('Missing CSS decl: ' + sel + ' -> ' + prop)
  const tok = raw.trim().split(/\s+/)[idx]
  if (/^\d+(?:\.\d+)?px$/.test(tok)) return Math.round(parseFloat(tok))
  if (/^\d*(?:\.\d+)?rem$/.test(tok)) return Math.round(parseFloat(tok) * 16)
  throw Error('Expected px/rem for ' + sel + ' ' + prop + '[' + idx + '], got: ' + raw)
}
const px = (s, k, i = 0) => pxFrom(rules, s, k, i)
const lpx = (s, k, i = 0) => pxFrom(loginRules, s, k, i)

function varPx(name) {
  const raw = light['--' + name]
  if (!raw) throw Error('Missing CSS var: --' + name)
  if (/^\d+(?:\.\d+)?px$/.test(raw)) return Math.round(parseFloat(raw))
  if (/^\d*(?:\.\d+)?rem$/.test(raw)) return Math.round(parseFloat(raw) * 16)
  if (/^\d+$/.test(raw)) return parseInt(raw, 10)
  throw Error('Expected numeric/px/rem for --' + name + ', got: ' + raw)
}

function calcSubtractPx(table, sel, prop, base) {
  const raw = table[sel]?.[prop]
  if (!raw) throw Error('Missing calc decl: ' + sel + ' -> ' + prop)
  const m = raw.match(/calc\(100%\s*-\s*(\d+(?:\.\d+)?)px\)/)
  if (!m) throw Error('Expected calc(100% - Npx) in ' + sel + ' ' + prop + ': ' + raw)
  return base - Math.round(parseFloat(m[1]))
}

function borderWidthPx(table, sel, prop) {
  const raw = table[sel]?.[prop]
  if (!raw) throw Error('Missing border decl: ' + sel + ' -> ' + prop)
  const m = raw.match(/(\d+(?:\.\d+)?)px/)
  if (!m) throw Error('No px width in ' + sel + ' ' + prop + ': ' + raw)
  return Math.round(parseFloat(m[1]))
}

function gridColPx(table, sel, idx) {
  const raw = table[sel]?.['grid-template-columns']
  if (!raw) throw Error('Missing grid-template-columns: ' + sel)
  const tok = raw.trim().split(/\s+/)[idx]
  if (!/^\d+(?:\.\d+)?px$/.test(tok)) throw Error('Expected px grid col: ' + sel + ' -> ' + raw)
  return Math.round(parseFloat(tok))
}

function extractJSExportInt(exportName) {
  const idx = mainJS.indexOf('"' + exportName + '"')
  if (idx === -1) throw Error('Missing JS export: ' + exportName)
  const getter = mainJS.slice(idx, idx + 120).match(/return\s+([a-zA-Z0-9_$]+)/)
  if (!getter) throw Error('No getter var for ' + exportName)
  const ident = getter[1].replace(/\$/g, '\\$')
  const window = mainJS.slice(idx, idx + 80000)
  const def = window.match(new RegExp('(?:^|[,;\\s])' + ident + '=(\\d+)(?=[,;\\s}])'))
  if (!def) throw Error('No numeric definition for ' + exportName + ' (' + getter[1] + ')')
  return parseInt(def[1], 10)
}

function extractAlbumConstants() {
  const vIdx = mainJS.indexOf('media_group_layout:{')
  if (vIdx === -1) throw Error('Missing media_group_layout in ' + mainJSFile)
  const vChunk = mainJS.slice(vIdx, vIdx + 320)
  const grab = k => {
    const m = vChunk.match(new RegExp(k + ':(\\d+)'))
    if (!m) throw Error('Missing media_group_layout.' + k)
    return parseInt(m[1], 10)
  }
  const gIdx = mainJS.indexOf('GNa3:function(')
  if (gIdx === -1) throw Error('Missing GNa3 module in ' + mainJSFile)
  const gChunk = mainJS.slice(gIdx, gIdx + 500)
  const gVars = {}
  for (const m of gChunk.matchAll(/n\.d\(t,"([a-z])",\(function\(\)\{return ([a-zA-Z0-9_$]+)\}\)\)/g)) {
    const def = gChunk.match(new RegExp('(?:const |,)' + m[2] + '=(\\d+)(?=[,;}])'))
    if (!def) throw Error('Missing GNa3.' + m[1])
    gVars[m[1]] = parseInt(def[1], 10)
  }
  const apzIdx = mainJS.indexOf('apzQ:function(')
  if (apzIdx === -1) throw Error('Missing apzQ module in ' + mainJSFile)
  const apzChunk = mainJS.slice(apzIdx, apzIdx + 420)
  const radM = apzChunk.match(/borderRadius:(\d+)/)
  const gapM = apzChunk.match(/spacing:(\d+)/)
  if (!radM || !gapM) throw Error('Missing apzQ borderRadius/spacing')
  const sqIdx = mainJS.indexOf('dynamic_layout_limit')
  if (sqIdx === -1) throw Error('Missing dynamic_layout_limit square tile code')
  const sqMatch = mainJS.slice(sqIdx, sqIdx + 260).match(/const [a-zA-Z0-9_$]+=(\d+);if\(![a-zA-Z0-9_$]+\)throw/)
  if (!sqMatch) throw Error('Missing square tile constant')
  return {
    pcAlbumMaxW: grab('max_width'),
    pcAlbumMinW: gVars.c,
    pcAlbumTargetH: grab('target_height'),
    pcAlbumGap: parseInt(gapM[1], 10),
    pcAlbumRadius: parseInt(radM[1], 10),
    pcAlbumMinH: gVars.h,
    pcAlbumMinItemW: gVars.a,
    pcAlbumMinVideoW: gVars.b,
    pcAlbumMaxRowThresh: gVars.f,
    pcAlbumMaxRowClamp: gVars.g,
    pcAlbumMaxMerged: gVars.d,
    pcAlbumDynLimit: grab('dynamic_layout_limit'),
    pcAlbumFitLoss: grab('acceptable_fit_loss'),
    pcAlbumSqTile: parseInt(sqMatch[1], 10),
  }
}

function extractMediaThumbSm() {
  const idx = mainJS.indexOf('Ie="img-media"')
  if (idx === -1) throw Error('Missing img-media module in ' + mainJSFile)
  const m = mainJS.slice(idx, idx + 120).match(/Te=(\d+);let [a-zA-Z0-9_$]+,[a-zA-Z0-9_$]+=(\d+)/)
  if (!m) throw Error('Missing media thumb small/large sizes in ' + mainJSFile)
  return parseInt(m[2], 10)
}

function extractLabelPreset() {
  const idx = mainJS.indexOf('color_palette:{enabled:!0,preset:')
  if (idx === -1) throw Error('Missing official 8-color label preset in ' + mainJSFile)
  const identMatch = mainJS.slice(idx, idx + 64).match(/preset:([a-zA-Z0-9_$]+)\}/)
  if (!identMatch) throw Error('Missing label preset identifier in ' + mainJSFile)
  const ident = identMatch[1].replace(/\$/g, '\\$')
  const before = mainJS.slice(Math.max(0, idx - 400), idx)
  const arr = before.match(new RegExp(ident + '=\\[("#[0-9A-Fa-f]{6}"(?:,"#[0-9A-Fa-f]{6}")+)\\]'))
  if (!arr) throw Error('Missing label preset array for ' + identMatch[1])
  return arr[1].split(',').map(s => parseHex(s.slice(1, -1)))
}

function extractRTFPreset() {
  const idx = mainJS.indexOf('{EXTRA_LARGE:')
  if (idx === -1) throw Error('Missing official RTF sizes/colors in ' + mainJSFile)
  const chunk = mainJS.slice(idx, idx + 260)
  const m = chunk.match(/\{EXTRA_LARGE:(\d+),LARGE:(\d+),MEDIUM:(\d+),SMALL:(\d+)\},[a-zA-Z0-9_$]+=\{BLACK:"(#[0-9a-fA-F]{6})",GREEN:"(#[0-9a-fA-F]{6})",YELLOW:"(#[0-9a-fA-F]{6})",ORANGE:"(#[0-9a-fA-F]{6})",RED:"(#[0-9a-fA-F]{6})"\}/)
  if (!m) throw Error('Malformed official RTF sizes/colors in ' + mainJSFile)
  return {
    sizes: [parseInt(m[4], 10), parseInt(m[3], 10), parseInt(m[2], 10), parseInt(m[1], 10)],
    colors: [parseHex(m[5]), parseHex(m[6]), parseHex(m[7]), parseHex(m[8]), parseHex(m[9])],
  }
}

function parseHex(v) {
  v = v.trim()
  if (/^#[\da-f]{3}$/i.test(v)) v = '#' + [...v.slice(1)].map(x => x + x).join('')
  if (!/^#[\da-f]{6}$/i.test(v)) throw Error('Invalid hex color: ' + v)
  return parseInt(v.substring(1), 16)
}

function hslToRgb(h, s, l) {
  h = ((h % 360) + 360) % 360
  s /= 100
  l /= 100
  const c = (1 - Math.abs(2 * l - 1)) * s
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1))
  const m = l - c / 2
  let r = 0, g = 0, b = 0
  if (h < 60) [r, g, b] = [c, x, 0]
  else if (h < 120) [r, g, b] = [x, c, 0]
  else if (h < 180) [r, g, b] = [0, c, x]
  else if (h < 240) [r, g, b] = [0, x, c]
  else if (h < 300) [r, g, b] = [x, 0, c]
  else [r, g, b] = [c, 0, x]
  return (Math.round((r + m) * 255) << 16) | (Math.round((g + m) * 255) << 8) | Math.round((b + m) * 255)
}

function parseColor(raw, theme) {
  let v = raw.trim()
  const varRef = v.match(/^var\(--([\w-]+)\)$/)
  if (varRef) v = (theme['--' + varRef[1]] ?? light['--' + varRef[1]] ?? '').trim()
  if (v === 'transparent') return { rgb: 0x000000, a: 0 }
  if (v.startsWith('#')) return { rgb: parseHex(v), a: 1 }
  const rgba = v.match(/^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)$/i)
  if (rgba) {
    const r = Math.round(+rgba[1]), g = Math.round(+rgba[2]), b = Math.round(+rgba[3])
    const a = rgba[4] !== undefined ? +rgba[4] : 1
    return { rgb: (r << 16) | (g << 8) | b, a }
  }
  const hsla = v.match(/^hsla?\(\s*([\d.]+)\s*,\s*([\d.]+)%\s*,\s*([\d.]+)%(?:\s*,\s*([\d.]+))?\s*\)$/i)
  if (hsla) {
    const rgb = hslToRgb(+hsla[1], +hsla[2], +hsla[3])
    const a = hsla[4] !== undefined ? +hsla[4] : 1
    return { rgb, a }
  }
  throw Error('Unsupported CSS color: ' + raw)
}

function composite(fg, bgRgb) {
  if (fg.a >= 1) return fg.rgb
  const a = fg.a
  return [16, 8, 0].reduce((p, shift) => {
    const bgc = (bgRgb >> shift) & 255
    const fgc = (fg.rgb >> shift) & 255
    return p * 256 + Math.round(bgc * (1 - a) + fgc * a)
  }, 0)
}

function parseShadowLayers(raw, theme) {
  const layers = []
  let depth = 0, start = 0
  for (let i = 0; i <= raw.length; i++) {
    const ch = raw[i]
    if (ch === '(') depth++
    else if (ch === ')') depth--
    else if ((ch === ',' && depth === 0) || i === raw.length) {
      const part = raw.slice(start, i).trim()
      if (part) {
        const inset = /\binset\b/.test(part)
        const cm = part.match(/(rgba?\([^)]+\)|hsla?\([^)]+\)|#[0-9a-fA-F]{3,6})/)
        if (cm) layers.push({ inset, ...parseColor(cm[1], theme) })
      }
      start = i + 1
    }
  }
  return layers
}

function hex6(n) { return '0x' + (n >>> 0).toString(16).padStart(6, '0') }
function fmtRGBA(c) { return 'rgbaColor{rgb:' + hex6(c.rgb) + ',a:' + Math.round(c.a * 255) + '}' }

// Copy official Zalo PC fonts (§1.5) deterministically from pc-dist/fonts/
const bundledFonts = [
  'zalo-font',
  'Zalo-Segoe-UI',
  'Zalo-Segoe-UI-Semibold',
  'Zalo-Segoe-UI-Text',
  'Zalo-Segoe-UI-Text-Semibold',
  'Zalo-Segoe-UI-Bold',
  'Zalo-Segoe-UI-Light',
  'Zalo-Segoe-UI-Semilight',
  'zalo-pc-screencap',
]
for (const name of bundledFonts) {
  const dir = path.join(pc, 'fonts')
  const file = fs.readdirSync(dir).find(f => f.startsWith(name + '.') && f.endsWith('.ttf'))
  if (!file) throw Error('Missing font in pc-dist/fonts: ' + name)
  fs.copyFileSync(path.join(dir, file), path.join(__dirname, 'internal/resources/assets', name + '.ttf'))
}

// Copy official Zalo PC SVG & PNG assets (§1.6) deterministically from pc-dist/assets/
const pcAssetsDir = path.join(pc, 'assets')
const outPCDir = path.join(__dirname, 'internal/resources/assets', 'pc')
fs.mkdirSync(outPCDir, { recursive: true })

// Format: [logicalName, ext, destRelPath]
const officialAssets = [
  // Branding & App Lock
  ['logo-new', 'svg', 'assets/logo-new.svg'],
  ['zl-logo', 'png', 'assets/pc/zl-logo.png'],
  ['avatar_zalo', 'png', 'assets/pc/avatar_zalo.png'],
  ['system_avatar', 'png', 'assets/pc/system_avatar.png'],
  // Contact Cards (F-044)
  ['contact-card--user', 'svg', 'assets/pc/contact-card--user.svg'],
  ['contact-card--OA', 'svg', 'assets/pc/contact-card--OA.svg'],
  ['Verified_24_Filled', 'svg', 'assets/pc/Verified_24_Filled.svg'],
  // Call Cards (F-053)
  ['call-incoming-audio', 'svg', 'assets/pc/call-incoming-audio.svg'],
  ['call-incoming-video', 'svg', 'assets/pc/call-incoming-video.svg'],
  ['call-incoming-missed-audio', 'svg', 'assets/pc/call-incoming-missed-audio.svg'],
  ['call-incoming-missed-video', 'svg', 'assets/pc/call-incoming-missed-video.svg'],
  ['call-incoming-missed-audio-grayscale', 'svg', 'assets/pc/call-incoming-missed-audio-grayscale.svg'],
  ['call-incoming-missed-video-grayscale', 'svg', 'assets/pc/call-incoming-missed-video-grayscale.svg'],
  ['call-outgoing-audio', 'svg', 'assets/pc/call-outgoing-audio.svg'],
  ['call-outgoing-video', 'svg', 'assets/pc/call-outgoing-video.svg'],
  ['call-outgoing-missed-audio', 'svg', 'assets/pc/call-outgoing-missed-audio.svg'],
  ['call-outgoing-missed-video', 'svg', 'assets/pc/call-outgoing-missed-video.svg'],
  ['call-rejected-audio', 'svg', 'assets/pc/call-rejected-audio.svg'],
  ['call-rejected-video', 'svg', 'assets/pc/call-rejected-video.svg'],
  // File MIME Icons (F-042)
  ['File_Pdf_48_Colored', 'svg', 'assets/pc/File_Pdf_48_Colored.svg'],
  ['File_Word_48_Colored', 'svg', 'assets/pc/File_Word_48_Colored.svg'],
  ['File_Excel_48_Colored', 'svg', 'assets/pc/File_Excel_48_Colored.svg'],
  ['File_Powerpoint_48_Colored', 'svg', 'assets/pc/File_Powerpoint_48_Colored.svg'],
  ['File_Zip_48_Colored', 'svg', 'assets/pc/File_Zip_48_Colored.svg'],
  ['File_Mov_48_Colored', 'svg', 'assets/pc/File_Mov_48_Colored.svg'],
  ['File_Image_48_Colored', 'svg', 'assets/pc/File_Image_48_Colored.svg'],
  ['File_Music_48_Colored', 'svg', 'assets/pc/File_Music_48_Colored.svg'],
  ['File_Txt_48_Colored', 'svg', 'assets/pc/File_Txt_48_Colored.svg'],
  ['File_Code_48_Colored', 'svg', 'assets/pc/File_Code_48_Colored.svg'],
  ['File_Folder_48_Colored', 'svg', 'assets/pc/File_Folder_48_Colored.svg'],
  ['File_Ai_48_Colored', 'svg', 'assets/pc/File_Ai_48_Colored.svg'],
  ['File_Pts_48_Colored', 'svg', 'assets/pc/File_Pts_48_Colored.svg'],
  ['File_Sketch_48_Colored', 'svg', 'assets/pc/File_Sketch_48_Colored.svg'],
  ['File_Dmg_48_Colored', 'svg', 'assets/pc/File_Dmg_48_Colored.svg'],
  ['File_Xml_48_Colored', 'svg', 'assets/pc/File_Xml_48_Colored.svg'],
  ['File_System_48_Colored', 'svg', 'assets/pc/File_System_48_Colored.svg'],
  ['File_Attachment_48_Colored', 'svg', 'assets/pc/File_Attachment_48_Colored.svg'],
  ['File_Empty_48_Colored', 'svg', 'assets/pc/File_Empty_48_Colored.svg'],
  // Reactions v2 (F-073)
  ['Like_24_emoji', 'svg', 'assets/pc/Like_24_emoji.svg'],
  ['Heart_24_emoji', 'svg', 'assets/pc/Heart_24_emoji.svg'],
  ['Smile_24_emoji', 'svg', 'assets/pc/Smile_24_emoji.svg'],
  ['Surprised_24_emoji', 'svg', 'assets/pc/Surprised_24_emoji.svg'],
  ['Cry_24_emoji', 'svg', 'assets/pc/Cry_24_emoji.svg'],
  ['Rage_24_emoji', 'svg', 'assets/pc/Rage_24_emoji.svg'],
  // Media / Status / Map / Cloud / E2EE / Mention
  ['chat_bubble_map', 'png', 'assets/pc/chat_bubble_map.png'],
  ['Play-Circle-Opacity', 'svg', 'assets/pc/Play-Circle-Opacity.svg'],
  ['media-expired', 'svg', 'assets/pc/media-expired.svg'],
  ['media-expired-soon', 'svg', 'assets/pc/media-expired-soon.svg'],
  ['media-auto-downloading', 'svg', 'assets/pc/media-auto-downloading.svg'],
  ['media-success-circle', 'svg', 'assets/pc/media-success-circle.svg'],
  ['z-cloud-yes', 'svg', 'assets/pc/z-cloud-yes.svg'],
  ['z-cloud-no', 'svg', 'assets/pc/z-cloud-no.svg'],
  ['on-cloud', 'svg', 'assets/pc/on-cloud.svg'],
  ['e2ee-lock', 'svg', 'assets/pc/e2ee-lock.svg'],
  ['icn_mentionall', 'png', 'assets/pc/icn_mentionall.png'],
  // Settings Theme Previews
  ['light', 'png', 'assets/pc/light.png'],
  ['dark', 'png', 'assets/pc/dark.png'],
  ['system', 'png', 'assets/pc/system.png'],
]

const pcAssetFiles = fs.readdirSync(pcAssetsDir)
const assetPaths = {}
const svgMeta = {}
for (const [name, ext, relDest] of officialAssets) {
  const rx = new RegExp('^' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\.[0-9a-f]+\\.' + ext + '$')
  const srcName = pcAssetFiles.find(f => rx.test(f))
  if (!srcName) throw Error('Missing official asset in pc-dist/assets: ' + name + '.' + ext)
  const srcPath = path.join(pcAssetsDir, srcName)
  fs.copyFileSync(srcPath, path.join(__dirname, 'internal/resources', relDest))
  assetPaths[name] = relDest
  if (ext === 'svg') {
    const raw = fs.readFileSync(srcPath, 'utf8')
    const vb = raw.match(/viewBox="([^"]+)"/)
    if (!vb) throw Error('Missing viewBox in ' + srcName)
    const parts = vb[1].trim().split(/\s+/).map(Number)
    const fillMatch = raw.match(/fill="(#[0-9a-fA-F]{3,6})"/)
    svgMeta[name] = {
      viewW: parts[2],
      viewH: parts[3],
      fill: fillMatch ? parseHex(fillMatch[1]) : 0,
      path: relDest,
    }
  }
}

const album = extractAlbumConstants()
const mediaThumbSm = extractMediaThumbSm()
const labelColors = extractLabelPreset()
const rtf = extractRTFPreset()
const convRowPitch = extractJSExportInt('CONVERSATION_ITEM_HEIGHT')
const contactItemH = extractJSExportInt('CONTACT_ITEM_HEIGHT')
const contactLabelH = extractJSExportInt('CONTACT_LABEL_HEIGHT')
const notiRowH = extractJSExportInt('NOTI_ITEM_HEIGHT')
const searchRowH = extractJSExportInt('SEARCH_ITEM_HEIGHT')

// Legacy 23 metrics (kept 100% backward-compatible with exact names & values)
const legacyDim = {
  navW: px('#sidebarNav.compact-mode.show-chat', 'width'),
  navEnd: px('body', '--nav-width'),
  rightW: px('body', '--right-side-width'),
  searchH: px('#contact-search', 'height'),
  fieldH: px('#contact-search-input', 'height'),
  fieldRadius: px('#contact-search-input', 'border-radius'),
  navH: px('.leftbar-tab', 'height'),
  rowX: px('.conv-item', 'margin', 1),
  rowY: px('.conv-item', 'margin'),
  rowPad: px('.conv-item', 'padding', 1),
  rowR: px('.conv-item', 'border-radius'),
  chatPad: px('.chat-item', 'padding-left'),
  cardR: px('.card', 'border-radius'),
  cardPad: px('.card', 'padding'),
  headerH: px('.chat-info__header', 'height'),
  itemH: px('.chat-info-general__item', 'height'),
  avaL: px('.zavatar.zavatar-l', 'width'),
  avaM: px('.zavatar.zavatar-m', 'width'),
  avaS: px('.zavatar.zavatar-s', 'width'),
  badgeH: px('.leftbar-unread', 'height'),
  inputInset: px('.chat-input-container', 'padding', 1),
  rowTitleH: px('.conv-item-title__name', 'height'),
  subGap: px('.conv-item-body__main', 'margin-top'),
}

// New exact metrics from compact-app-pc.css, login-startup.css, compact-app-pc.js & logo-new.svg
// Prefixed with `pc` to guarantee zero collisions with any package-level declarations.
const extraDim = {
  // Window Dimensions (§1.1, from window-manager.ts & auxiliary-windows.ts)
  pcMainDefaultW: extractTSInt(winMgrTS, 'defaultWidth'),
  pcMainDefaultH: extractTSInt(winMgrTS, 'defaultHeight'),
  pcMainMinW: extractTSInt(winMgrTS, 'defaultMinWidth'),
  pcMainMinH: extractTSInt(winMgrTS, 'defaultMinHeight'),
  pcLoginW: extractTSInt(winMgrTS, 'defaultLoginWidth'),
  pcLoginH: extractTSInt(winMgrTS, 'defaultLoginHeight'),
  pcLoginMinW: extractTSInt(winMgrTS, 'minLoginWidth'),
  pcLoginMinH: extractTSInt(winMgrTS, 'minLoginHeight'),
  pcPTVDefaultW: extractTSInt(auxWinTS, 'PHOTO_VIEWER_WIDTH'),
  pcPTVDefaultH: extractTSInt(auxWinTS, 'PHOTO_VIEWER_HEIGHT'),
  pcPTVMinW: extractTSInt(auxWinTS, 'PHOTO_VIEWER_MIN_WIDTH'),
  pcPTVMinH: extractTSInt(auxWinTS, 'PHOTO_VIEWER_MIN_HEIGHT'),
  pcNotifW: extractTSInt(auxWinTS, 'ZNOTIFICATION_WIDTH'),
  pcNotifH: extractTSInt(auxWinTS, 'ZNOTIFICATION_HEIGHT'),
  pcNotifMargin: extractTSInt(auxWinTS, 'ZNOTIFICATION_MARGIN'),

  // Titlebar & Left Navigation Rail
  pcTitleBarH: px('.titlebar', 'height'),
  pcNavAvatarH: px('.nav__tabs__zalo', 'height'),
  pcNavAvatarTop: px('.nav__tabs__zalo', 'padding-top'),
  pcNavIconBox: calcSubtractPx(rules, '.leftbar-tab .mmi-icon-wr', 'width', legacyDim.navW),
  pcNavIconR: px('.leftbar-tab .mmi-icon-wr', 'border-radius'),
  pcNavIconSz: px('.leftbar-tab .internal-icon', 'font-size'),
  pcNavUnreadOutline: borderWidthPx(rules, '.leftbar-unread-badge', 'outline'),

  // Login QR Screen (from login-startup.css + logo-new.svg)
  pcLoginTitleH: lpx('.login-title-bar', 'height'),
  pcLoginWinBtnW: lpx('.login-title-bar__close-icon', 'width'),
  pcLoginWinBtnH: lpx('.login-title-bar__close-icon', 'height'),
  pcLoginPadY: lpx('.login-qr-page', 'padding', 0),
  pcLoginPadX: lpx('.login-qr-page', 'padding', 1),
  pcLoginGap: lpx('.login-qr-page', 'gap'),
  pcLoginSectionGap: lpx('.login-qr-page .title', 'gap'),
  pcLoginQRBox: lpx('.login-qr__frame-qr', 'width'),
  pcLoginQRMask: lpx('.login-qr__frame-qr .mask', 'width'),
  pcLoginQRR: lpx('#qrcode-container.qr-v2', 'border-radius'),
  pcLoginQRPad: lpx('#qrcode-container.qr-v2', 'padding'),
  pcLoginQRImg: lpx('#qrcode-img.qr-v2', 'width'),
  pcLoginQRV1Box: lpx('#qrcode-container', 'width'),
  pcLoginQRV1R: lpx('#qrcode-container', 'border-radius'),
  pcLoginScanAva: lpx('.qr-ava-overlay>.qr-ava', 'width'),
  pcLoginReloadSz: lpx('.qrcode-expired .qr-reload-container', 'width'),
  pcLoginInstrMaxW: lpx('.login-qr-page .instructions', 'max-width'),
  pcLoginInstrGap: lpx('.login-qr-page .instructions', 'gap'),
  pcLoginLogoW: lpx('.sign-in-logo', 'width'),
  pcLoginLogoH: lpx('.screen-old-app .screen-old-app__logo', 'height'),
  pcLoginLogoViewW: svgMeta['logo-new'].viewW,
  pcLoginLogoViewH: svgMeta['logo-new'].viewH,

  // Conversation List, Search & Priority/Other Filter Bar
  pcConvListW: legacyDim.navEnd - legacyDim.navW,
  pcConvRowPitch: convRowPitch,
  pcConvRowInnerH: convRowPitch - 2 * legacyDim.rowY,
  pcConvSkeletonH: px('#conv-skeleton .sk-item', 'height'),
  pcConvPreviewH: px('.conv-item-body__main', 'height'),
  pcConvActionSz: px('.conv-item:hover .conv-action__menu', 'width'),
  pcSearchPadX: px('#contact-search', 'padding', 1),
  pcSearchBtnSz: px('#contact-search .action-btn', 'width'),
  pcSearchBtnIconSz: px('#contact-search .action-btn>i', 'font-size'),
  pcFilterBarH: px('.tab-main.small', 'height'),
  pcFilterPillH: px('.msg-filters-bar.ver3 .dd-lbl', 'height'),
  pcFilterPillR: px('.msg-filters-bar.ver3 .dd-lbl', 'border-radius'),
  pcTabIndicatorH: px('.tab-main .tab-indicator', 'height'),

  // Chat Header & Timeline / Bubbles / Quotes / Reactions
  pcHeaderPadX: px('header', 'padding', 1),
  pcHeaderTitleH: px('.header-title', 'height'),
  pcHeaderBtnMargin: px('.header-btn', 'margin', 1),
  pcSeenAvaSz: px('.seen-msg-stt__avt', 'width'),
  pcStatusPillH: px('.bubble-message-status', 'height'),
  pcStatusPillR: px('.bubble-message-status', 'border-radius'),
  pcDatePillR: px('.chat-date>span', 'border-radius'),
  pcReactListH: px('.message-reaction-container-v2 .reacts-list', 'height'),
  pcReactListR: px('.message-reaction-container-v2 .reacts-list', 'border-radius'),
  pcReactEmojiSz: px('.message-reaction-container-v2 .msg-reaction-icon.react-icon span', 'width'),
  pcReactLegacyR: px('.reacts-list', 'border-radius'),
  pcHoverActH: px('.chat-message__actions', 'height'),
  pcHoverActR: px('.chat-message__actions', 'border-radius'),
  pcHoverActW4: px('.chat-message__actions', 'width'),
  pcQuoteBannerH: px('.chat-box-input .quote-banner', 'height'),
  pcQuoteBannerR: px('.chat-box-input .quote-banner', 'border-radius'),
  pcQuoteCardR: px('.quote-banner', 'border-radius'),
  pcQuoteLineW: px('.quote-line', 'width'),
  pcQuoteThumbSz: px('.quote-banner-thumb', 'width'),

  // Composer Bar & RTF
  pcComposerBarH: px('.chat-box-bar', 'height'),
  pcComposerToolbarH: px('#ztoolbar.chat-input-v2', 'height'),
  pcInputPadY: px('.chat-input-container', 'padding', 0),
  pcInputScrollMaxH: px('.chat-input-container .chat-input-scrollable', 'max-height'),
  pcRTFMiniH: px('.chat-input-container.--rtf-mode.--rtf-mini-mode', 'height'),
  pcRTFBtnSz: px('.rtf-tools-v2 .rtf-tool-button.z--btn--v2.icon-only.medium', 'height'),
  pcRTFIconSz: px('.rtf-tools-v2 .rtf-tool-button.z--btn--v2.icon-only.medium>.pre', 'font-size'),

  // Context Menus, Modals, Buttons, Toasts, Badges & Scrollbars
  pcMenuItemH: px('.zmenu-item', 'height'),
  pcMenuItemLgH: px('.zmenu-item.lg', 'height'),
  pcMenuItemSubH: px('.zmenu-item.subtitle', 'height'),
  pcMenuItemR: px('.zmenu-item', 'border-radius'),
  pcMenuItemPadX: px('.zmenu-item', 'padding', 1),
  pcMenuMinW: px('.zmenu-body', 'min-width'),
  pcMenuSubMinW: px('.zmenu-body.has-submenu', 'min-width'),
  pcMenuMaxW: px('.zmenu-body', 'max-width'),
  pcMenuR: px('.zmenu-body.content-only', 'border-radius'),
  pcMenuPad: px('.zmenu-body.content-only', 'padding', 0),
  pcMenuIconSz: px('.zmenu-item>.menu-icon', 'font-size'),
  pcMenuIconGap: px('.zmenu-item>.menu-icon.left', 'margin-right'),
  pcMenuSepH: px('.zmenu-separator', 'height'),
  pcModalDefaultW: px('.zl-modal__dialog', 'width'),
  pcModalMaxH: px('.zl-modal__dialog', 'max-height'),
  pcModalR: px('.zl-modal__dialog', 'border-radius'),
  pcModalHdrH: px('.zl-modal__dialog__header', 'height'),
  pcBtnR: px('.z--btn--v2', 'border-radius'),
  pcBtnSmH: px('.z--btn--v2.small', 'height'),
  pcBtnMdH: px('.z--btn--v2.medium', 'height'),
  pcBtnLgH: px('.z--btn--v2.large', 'height'),
  pcBtnPadX: px('.z--btn--v2', 'padding', 1),
  pcToastR: px('.toast', 'border-radius'),
  pcToastV2R: px('.toast-v2 .toast-content', 'border-radius'),
  pcToastV2W: px('.toast-v2 .toast-content', 'width'),
  pcBadgeDotSm: px('.z-noti-badge.--dot.--small', 'width'),
  pcBadgeDotLg: px('.z-noti-badge.--dot.--big', 'width'),
  pcBadgeCntSm: px('.z-noti-badge.--counter.--small', 'height'),
  pcBadgeCntLg: px('.z-noti-badge.--counter.--big', 'height'),
  pcScrollThumbW: px('.zl-modal__dialog-body::-webkit-scrollbar', 'width'),
  pcScrollThumbR: px('.zl-modal__dialog-body::-webkit-scrollbar-thumb', 'border-radius'),

  // Right Info Panel, Popovers, Settings, Contacts, App Lock, Photo Viewer
  pcInfoToolW: px('.header-info__tool__button', 'width'),
  pcInfoToolH: px('.header-info__tool__button', 'height'),
  pcInfoSecHdrH: px('.chat-info-general__section__header', 'height'),
  pcInfoSecSepH: borderWidthPx(rules, '.chat-info-general__section--border', 'border-top'),
  pcInfoItem2H: px('.chat-info-general__item.-line-2', 'height'),
  pcMediaThumbSm: mediaThumbSm,
  pcMediaThumbLg: px('.media-store-preview-item', 'width'),
  pcMediaThumbR: px('.media-store-preview-item', 'border-radius'),
  pcMentionPopW: px('.mention-popover', 'width'),
  pcMentionPopH: px('.mention-popover', 'height'),
  pcMentionItemH: px('.mention-popover__item', 'height'),
  pcStickerPopW: px('.sticker-selector', 'width'),
  pcStickerTabH: px('.sticker-selector__menu', 'height'),
  pcStickerTile: px('.sticker-selector__content__item', 'width'),
  pcEmojiTabH: px('.emoji-tabs', 'height'),
  pcSettingMenuW: px('.setting-menu', 'width'),
  pcSettingHdrH: px('.setting-menu__header', 'height'),
  pcSettingItemH: px('.setting-menu__item', 'height'),
  pcContactMenuH: px('.contact-tab-v2>.menu-contact>.menu-item', 'height'),
  pcContactRowH: px('.contact-pages.page-container .contact-item-v2-wrapper', 'height'),
  pcContactItemH: contactItemH,
  pcContactLabelH: contactLabelH,
  pcContactAlphaH: px('.contact-pages.page-container .contact-item-v2-alpha__section', 'height'),
  pcNotiRowH: notiRowH,
  pcSearchRowH: searchRowH,
  pcAppLockW: px('.app-lock__container', 'width'),
  pcPTVTitleH: px('.image-caption-layout.media-viewer .media-viewer__header', 'height'),
  pcPTVBottomH: px('.image-show__bottom', 'height'),
  pcPTVSliderW: gridColPx(rules, '.image-show-content-layout', 1),
  pcPTVThumb: px('.image-show__thumb', 'width'),
  pcPTVArrowSz: px('.image-show__btn__inside', 'width'),

  // Full Avatar Scale (supplements avaS=32, avaM=40, avaL=48)
  pcAvaXXS: px('.zavatar.zavatar-xxs', 'width'),
  pcAvaXS: px('.zavatar.zavatar-xs', 'width'),
  pcAvaXL: px('.zavatar.zavatar-xl', 'width'),
  pcAvaXXL: px('.zavatar.zavatar-xxl', 'width'),
  pcAvaXXLL: px('.zavatar.zavatar-xxll', 'width'),
  pcAvaXXXL: px('.zavatar.zavatar-xxxl', 'width'),

  // Message Cards & Photo Album Constants
  pcFileCardW: px('.card.card--file', 'width'),
  pcOACardW: px('.card.card--oa', 'width'),
  pcLinkThumbSz: px('.card--link-img', 'width'),
  pcPollMinW: px('.group-poll-message-v3>.poll-detail', 'min-width'),
  pcPollMaxW: px('.group-poll-message-v3>.poll-detail', 'max-width'),
  pcPollCardR: px('.group-poll-message-v3>.poll-detail', 'border-radius'),
  pcReminderW: px('.reminder-info-v2', 'width'),
  pcReminder1on1W: px('.reminder-info-v2__one', 'width'),
  pcCallCardMinW: px('.call-msg', 'min-width'),
  pcCallMsgMinW: px('.call-message', 'min-width'),
  pcCallMsgMaxW: px('.call-message', 'max-width'),
  pcVoiceMaxW: px('.voice-message-normal', 'max-width'),
  pcLocMaxW: px('.location-message__container', 'max-width'),
  pcContactCardH: px('.contact-card__container', 'height'),
  pcLabelDotSz: px('.label-color', 'width'),
  ...album,

  // Typography Scale (from :root --f* and .typography--variant-*)
  pcFont10: varPx('f10'),
  pcFont12: varPx('f12'),
  pcFont13: varPx('f13'),
  pcFont14: varPx('f14'),
  pcFont15: varPx('f15'),
  pcFont16: varPx('f16'),
  pcFont18: varPx('f18'),
  pcFont24: varPx('f24'),
  pcFont32: varPx('f32'),
  pcFontH1: px('.typography--variant-h1', 'font-size'),
  pcFontH2: px('.typography--variant-h2', 'font-size'),
  pcFontH3: px('.typography--variant-h3', 'font-size'),
  pcFontH4: px('.typography--variant-h4', 'font-size'),
  pcFontChatTitle: px('.typography--variant-chatTitle', 'font-size'),
  pcFontInput: px('.rich-input', 'font-size'),
  pcFontBody: px('.typography--variant-body', 'font-size'),
  pcFontSmall: lpx('.login-error-message', 'font-size'),
  pcFontFootnote: px('.typography--variant-footnote', 'font-size'),
  pcFontBadge: px('.leftbar-unread', 'font-size'),

  // Spacing Scale (from :root --space-*)
  pcSpaceXXS: varPx('space-xxs'),
  pcSpaceXS: varPx('space-xs'),
  pcSpaceSM: varPx('space-sm'),
  pcSpaceMD: varPx('space-md'),
  pcSpaceLG: varPx('space-lg'),
  pcSpaceXL: varPx('space-xl'),
  pcSpaceXXL: varPx('space-xxl'),

  // Font Weight Scale (from :root --light..--black)
  pcWeightLight: varPx('light'),
  pcWeightThin: varPx('thin'),
  pcWeightRegular: varPx('regular'),
  pcWeightMedium: varPx('medium'),
  pcWeightSemibold: varPx('semibold'),
  pcWeightBold: varPx('bold'),
  pcWeightExtraBold: varPx('extrabold'),
  pcWeightBlack: varPx('black'),
}

// Legacy 20 palette fields (preserved identically in name & RGB values)
// Format: [goField, cssVar, compositeBackingField]
const colorSpecs = [
  // Original 20 fields
  ['bg', 'layer-background', null],
  ['fg', 'text-primary', null],
  ['sub', 'text-secondary', null],
  ['soft', 'text-placeholder', null],
  ['accent', 'text-information', null],
  ['nav', 'layer-background-navbar-normal', null],
  ['navFG', 'icon-navbar-normal', null],
  ['navOn', 'layer-background-navbar-selected', 'nav'],
  ['selected', 'layer-background-selected', 'bg'],
  ['hover', 'layer-background-hover', 'bg'],
  ['chat', 'layer-background-CSC', null],
  ['tile', 'button-secondary-neutral-normal', 'bg'],
  ['field', 'input-field-bg-filled', 'bg'],
  ['sent', 'blue-message', 'chat'],
  ['received', 'white-message', 'chat'],
  ['line', 'divider', 'bg'],
  ['lightLine', 'divider-subtle', 'bg'],
  ['err', 'text-errors', null],
  ['canvas', 'surface-background', null],
  ['label', 'icon-secondary', null],

  // Titlebar, Surfaces & Nav Rail states
  ['titleBar', 'title-bar', null],
  ['subtle', 'layer-background-subtle', 'bg'],
  ['subtleBg', 'layer-background-subtle', 'bg'],
  ['surfaceSubtle', 'surface-background-subtle', null],
  ['surfaceOverlay', 'surface-background-overlay', null],
  ['pinned', 'layer-background-pinned', 'bg'],
  ['bgDisabled', 'layer-background-disabled', 'bg'],
  ['navHover', 'layer-background-navbar-hover', 'nav'],
  ['navIconOff', 'icon-navbar-disabled', 'nav'],
  ['leftMenu', 'layer-background-leftmenu', null],
  ['leftMenuHover', 'layer-background-leftmenu-hover', 'leftMenu'],
  ['leftMenuSelected', 'layer-background-leftmenu-selected', 'leftMenu'],

  // Borders & Dividers
  ['lineBold', 'divider-bold', 'bg'],
  ['dividerBold', 'divider-bold', 'bg'],
  ['border', 'border', 'bg'],
  ['borderSubtle', 'border-subtle', 'bg'],
  ['borderBold', 'border-bold', 'bg'],
  ['borderFocus', 'border-focused', null],
  ['borderAdmin', 'border-highlight', null],
  ['borderHover', 'border-hover', 'bg'],
  ['borderErr', 'border-errors', null],
  ['borderSuccess', 'border-success', null],
  ['borderWarn', 'border-warning', null],

  // Inputs & Selection
  ['fieldHover', 'input-field-bg-filled-hover', 'bg'],
  ['fieldFocus', 'input-field-bg-filled-pressed', 'bg'],
  ['inputOutlineBg', 'input-field-bg-outline', 'bg'],
  ['inputFocusBorder', 'input-field-bg-outline-pressed', null],
  ['inputSelBg', 'HL_input', 'bg'],

  // Buttons (Primary, Tonal, Neutral, Danger, Danger Tonal)
  ['btnPrimary', 'button-primary-normal', null],
  ['btnPrimaryHover', 'button-primary-hover', null],
  ['btnPrimaryPress', 'button-primary-pressed', null],
  ['btnPrimaryOff', 'button-primary-disabled', null],
  ['btnPrimaryFG', 'button-primary-text', null],
  ['btnPrimaryOffFG', 'button-primary-text-disabled', null],
  ['btnTonal', 'button-primary-tonal-normal', 'bg'],
  ['tonalBg', 'button-primary-tonal-normal', 'bg'],
  ['btnTonalHover', 'button-primary-tonal-hover', 'bg'],
  ['btnTonalPress', 'button-primary-tonal-pressed', 'bg'],
  ['btnTonalFG', 'button-primary-tonal-text', null],
  ['tileHover', 'button-secondary-neutral-hover', 'bg'],
  ['tilePress', 'button-secondary-neutral-pressed', 'bg'],
  ['btnDanger', 'button-danger-normal', null],
  ['btnDangerHover', 'button-danger-hover', null],
  ['btnDangerPress', 'button-danger-pressed', null],
  ['btnDangerFG', 'button-danger-text', null],
  ['btnDangerTonal', 'button-danger-tonal-normal', 'bg'],
  ['btnDangerTonalHover', 'button-danger-tonal-hover', 'bg'],
  ['btnDangerTonalFG', 'button-danger-tonal-text', null],

  // Messages, Quotes, Reactions & Highlights
  ['sentSelected', 'blue-message-selected', 'chat'],
  ['recvSelected', 'white-message-selected', 'chat'],
  ['sentQuoteBg', 'blue-quote', 'sent'],
  ['sentQuoteSelected', 'blue-quote-selected', 'sentSelected'],
  ['recvQuoteBg', 'white-quote', 'received'],
  ['recvQuoteSelected', 'white-quote-selected', 'recvSelected'],
  ['quoteFG', 'text-quote', null],
  ['mentionFG', 'text-mention', null],
  ['searchMark', 'text-search-highlight', null],
  ['jumpHighlight', 'jump-to-message', null],
  ['reactBg', 'reaction-background', 'chat'],
  ['sysPillBg', 'bg-message-info', 'chat'],
  ['stampPillBg', 'timestamp', 'chat'],
  ['bubbleTime', 'N90', null],
  ['bubbleTimeMuted', 'BA50', 'received'],
  ['vttBtnBg', 'vtt-normal-button-bg', 'received'],
  ['vttBtnHover', 'vtt-hover-button-bg', 'received'],

  // Badges, Dots, Icons & Semantic States
  ['badgeRed', 'icon-count-noti-enable-bg', null],
  ['redDot', 'red-dot', null],
  ['badgeMuted', 'icon-count-noti-disable-bg', null],
  ['mutedBadge', 'icon-count-noti-disable-bg', null],
  ['orangeDot', 'OR60', null],
  ['greyDot', 'grey-dot', null],
  ['onlineDot', 'success', null],
  ['success', 'text-success', null],
  ['warning', 'text-warning', null],
  ['fgDisabled', 'text-disabled', null],
  ['onColor', 'text-on-color', null],
  ['onColorDisabled', 'text-on-disabled-color', null],
  ['link', 'cta-link', null],
  ['linkHover', 'cta-link-hover', null],
  ['linkPress', 'cta-link-pressed', null],
  ['tabText', 'tab-txt', null],
  ['iconPrimary', 'icon-primary', null],
  ['iconHoverBg', 'icon-hover-bg', 'bg'],
  ['iconDisabled', 'icon-disabled', null],
  ['activeBg', 'background-activeness', null],
  ['activeOffBg', 'background-activeness-disabled', null],
  ['scrollThumb', 'background-inactiveness-subtle', null],
  ['closeHoverBg', 'R55', null],
  ['infoBg', 'layer-information-background', 'bg'],
  ['notiUnreadBg', 'B10', 'bg'],
  ['neutralInfoBg', 'layer-neutral-information-background', 'bg'],
  ['errBg', 'layer-error-background', 'bg'],
  ['successBg', 'layer-success-background', 'bg'],
  ['warnBg', 'layer-warning-background', 'bg'],
  ['tipBg', 'tip-bg', null],

  // Overlays & Photo Viewer (PTV)
  ['toastBg', 'toast', 'bg'],
  ['ptvBg', 'layer-background-ptv', null],
  ['ptvBar', 'HL_photo-bg', null],
  ['ptvSlider', 'layer-background-ptv-thumbslider', null],
  ['ptvTitle', 'title-ptv', null],
]

// True RGBA fields (for tint/shadow/overlay calls)
const rgbaSpecs = [
  ['scrim', 'curtain'],
  ['scrimSubtle', 'curtain-subtle'],
  ['scrimBold', 'curtain-bold'],
  ['toastAlpha', 'toast'],
  ['stampAlpha', 'timestamp'],
  ['sysPillAlpha', 'bg-message-info'],
  ['floatingMenuAlpha', 'floating-menu'],
  ['inputSelAlpha', 'HL_input'],
  ['vttBtnAlpha', 'vtt-normal-button-bg'],
  ['vttBtnHoverAlpha', 'vtt-hover-button-bg'],
  ['borderAlpha', 'border'],
  ['dividerBoldAlpha', 'divider-bold'],
  ['dividerOnColorAlpha', 'divider-on-color'],
  ['controlAlpha', 'background-control-alpha'],
  ['controlAlphaHover', 'background-control-alpha-hover'],
]

const accentNames = ['blue', 'green', 'grey', 'orange', 'pink', 'purple', 'red', 'skyblue', 'steal', 'stealblue', 'yellow']

function buildTheme(theme) {
  const get = k => {
    const v = theme['--' + k] ?? light['--' + k]
    if (v === undefined) throw Error('Missing CSS custom property --' + k)
    return v
  }
  const resolved = {}
  const entries = []
  for (const [name, key, backing] of colorSpecs) {
    const c = parseColor(get(key), theme)
    const bgRgb = backing ? resolved[backing] : 0
    if (c.a < 1 && !backing) throw Error('Alpha color --' + key + ' needs composite backing for ' + name)
    const rgb = c.a < 1 ? composite(c, bgRgb) : c.rgb
    resolved[name] = rgb
    entries.push(name + ':' + hex6(rgb))
  }
  for (const [name, key] of rgbaSpecs) {
    entries.push(name + ':' + fmtRGBA(parseColor(get(key), theme)))
  }
  // Exact CSS box-shadow layers from --shadow-bubble, --shadow-overlay, --shadow-overflow
  const shBubble = parseShadowLayers(get('shadow-bubble'), theme)
  const shOverlay = parseShadowLayers(get('shadow-overlay'), theme)
  const shOverflow = parseShadowLayers(get('shadow-overflow'), theme)
  const zeroRGBA = { rgb: 0, a: 0 }
  const bOuter = shBubble.find(x => !x.inset) ?? zeroRGBA
  const bInset = shBubble.find(x => x.inset) ?? zeroRGBA
  const oOuters = shOverlay.filter(x => !x.inset)
  const oLine = oOuters[0] ?? zeroRGBA
  const oDrop = oOuters[1] ?? oLine
  const ovOuters = shOverflow.filter(x => !x.inset)
  const ovDrop = ovOuters[1] ?? ovOuters[0] ?? zeroRGBA
  entries.push('shadowBubble:' + fmtRGBA(bOuter))
  entries.push('shadowBubbleInset:' + fmtRGBA(bInset))
  entries.push('shadowOverlay:' + fmtRGBA(oLine))
  entries.push('shadowOverlayDrop:' + fmtRGBA(oDrop))
  entries.push('shadowOverflow:' + fmtRGBA(ovDrop))

  // All 11 official Zalo Design System accent families
  const accentEntries = accentNames.map(a => {
    const sw = [
      'bg:' + hex6(parseColor(get('accent-' + a + '-bg'), theme).rgb),
      'bgBold:' + hex6(parseColor(get('accent-' + a + '-bg-bold'), theme).rgb),
      'bgSubtle:' + hex6(parseColor(get('accent-' + a + '-bg-subtle'), theme).rgb),
      'border:' + hex6(parseColor(get('accent-' + a + '-border'), theme).rgb),
      'borderBold:' + hex6(parseColor(get('accent-' + a + '-border-bold'), theme).rgb),
      'borderSubtle:' + hex6(parseColor(get('accent-' + a + '-border-subtle'), theme).rgb),
      'icon:' + hex6(parseColor(get('accent-' + a + '-icon'), theme).rgb),
      'text:' + hex6(parseColor(get('accent-' + a + '-text'), theme).rgb),
    ]
    return a + ':accentSwatch{' + sw.join(',') + '}'
  })
  entries.push('accents:accentSet{' + accentEntries.join(',') + '}')
  return entries.join(',')
}

// Call window dark palette extracted strictly from :root Dark Neutral (--DN*) & semantic tokens
function buildCallPalette() {
  const g = k => hex6(parseColor(light['--' + k], light).rgb)
  return [
    'backdrop:' + g('DN0'),
    'window:' + g('DN15'),
    'canvas:' + g('DN10'),
    'pill:' + g('DN30'),
    'button:' + g('DN40'),
    'buttonOffBg:' + g('DN200'),
    'buttonOffFG:' + g('DN20'),
    'endCall:' + g('R55'),
    'meter:' + g('G55'),
    'fg:' + g('DN200'),
    'sub:' + g('DN90'),
    'border:' + g('DN50'),
  ].join(',')
}

// Avatar fallback palette extracted from --D_Gradient_* start stops
const avatarGradients = [
  'D_Gradient_B55B30',
  'D_Gradient_SKB55GR55',
  'D_Gradient_GR60GR40',
  'D_Gradient_OR60Y55',
  'D_Gradient_PU60B40',
  'D_Gradient_PU55PK25',
  'D_Gradient_PK55PK25',
].map(k => {
  const m = light['--' + k]?.match(/#[0-9a-fA-F]{3,6}/)
  if (!m) throw Error('Missing gradient color in --' + k)
  return parseHex(m[0])
})

const brandBlue = parseHex(light['--B55'])
const sortedIcons = Object.entries(icons).sort((a, b) => a[0].localeCompare(b[0]))
const sortedAssets = Object.entries(assetPaths).sort((a, b) => a[0].localeCompare(b[0]))
const sortedSVGMeta = Object.entries(svgMeta).sort((a, b) => a[0].localeCompare(b[0]))

// Unprefixed aliases for all non-colliding extraDim constants so peers using either
// `pcFoo` or `foo` (from UI-SPEC-EXACT.md §1.3) compile cleanly.
// Excluded due to package-level declarations in actions.go: menuMinW, menuSubMinW, menuMaxW, menuSepH.
const aliasSkip = new Set(['menuMinW', 'menuSubMinW', 'menuMaxW', 'menuSepH'])
const extraAliases = Object.keys(extraDim)
  .map(k => {
    if (!k.startsWith('pc')) return null
    const rest = k.slice(2)
    let alias
    if (rest.startsWith('RTF')) alias = 'rtf' + rest.slice(3)
    else if (rest.startsWith('PTV')) alias = 'ptv' + rest.slice(3)
    else if (rest.startsWith('OA')) alias = 'oa' + rest.slice(2)
    else alias = rest[0].toLowerCase() + rest.slice(1)
    if (aliasSkip.has(alias) || alias in legacyDim) return null
    return [alias, k]
  })
  .filter(Boolean)

const paletteUint32Fields = colorSpecs.map(([n]) => n)
const paletteRGBAFields = [
  ...rgbaSpecs.map(([n]) => n),
  'shadowBubble', 'shadowBubbleInset', 'shadowOverlay', 'shadowOverlayDrop', 'shadowOverflow',
]

const src = [
  '// Code generated by generate.cjs from ' + mainCSSFile + ', ' + loginCSSFile + ', and ' + mainJSFile + '. DO NOT EDIT.',
  'package desktop',
  '',
  'const (',
  ...Object.entries(legacyDim).map(([k, v]) => '\t' + k + ' = ' + v),
  '',
  ...Object.entries(extraDim).map(([k, v]) => '\t' + k + ' = ' + v),
  '',
  ...extraAliases.map(([a, k]) => '\t' + a + ' = ' + k),
  '',
  '\tpcBrandBlue uint32 = ' + hex6(brandBlue),
  ')',
  '',
  'type rgbaColor struct {',
  '\trgb uint32',
  '\ta   uint8',
  '}',
  '',
  'type accentSwatch struct {',
  '\tbg, bgBold, bgSubtle, border, borderBold, borderSubtle, icon, text uint32',
  '}',
  '',
  'type accentSet struct {',
  '\t' + accentNames.join(', ') + ' accentSwatch',
  '}',
  '',
  'type callPalette struct {',
  '\tbackdrop, window, canvas, pill, button, buttonOffBg, buttonOffFG, endCall, meter, fg, sub, border uint32',
  '}',
  '',
  'type pcSVGInfo struct {',
  '\tviewW, viewH float32',
  '\tfill         uint32',
  '\tpath         string',
  '}',
  '',
  'type palette struct {',
  '\t' + paletteUint32Fields.join(', ') + ' uint32',
  '\t' + paletteRGBAFields.join(', ') + ' rgbaColor',
  '\taccents accentSet',
  '}',
  '',
  'var day = palette{' + buildTheme(light) + '}',
  'var night = palette{' + buildTheme(dark) + '}',
  'var pcCallPalette = callPalette{' + buildCallPalette() + '}',
  'var pcLabelColors = [' + labelColors.length + ']uint32{' + labelColors.map(hex6).join(', ') + '}',
  'var pcRTFColors = [' + rtf.colors.length + ']uint32{' + rtf.colors.map(hex6).join(', ') + '}',
  'var pcRTFFontSizes = [' + rtf.sizes.length + ']int{' + rtf.sizes.join(', ') + '}',
  'var pcAvatarPalette = [' + avatarGradients.length + ']uint32{' + avatarGradients.map(hex6).join(', ') + '}',
  '',
  'var pcAssets = map[string]string{',
  ...sortedAssets.map(([k, p]) => '\t' + JSON.stringify(k) + ': ' + JSON.stringify(p) + ','),
  '}',
  '',
  'var pcSVGMeta = map[string]pcSVGInfo{',
  ...sortedSVGMeta.map(([k, v]) => '\t' + JSON.stringify(k) + ': {viewW: ' + v.viewW + ', viewH: ' + v.viewH + ', fill: ' + hex6(v.fill) + ', path: ' + JSON.stringify(v.path) + '},'),
  '}',
  '',
  'var icons = map[string]rune{',
  ...sortedIcons.map(([k, v]) => '\t' + JSON.stringify(k) + ': 0x' + v.toString(16) + ','),
  '}',
  '',
]

fs.writeFileSync(path.join(__dirname, 'internal/desktop/style_gen.go'), src.join('\n'))

console.log(
  mainCSSFile,
  '+', loginCSSFile,
  Object.keys(rules).length + Object.keys(loginRules).length, 'selectors,',
  sortedIcons.length, 'icon codes,',
  Object.keys(legacyDim).length + Object.keys(extraDim).length, 'metrics,',
  paletteUint32Fields.length, 'rgb tokens,',
  paletteRGBAFields.length, 'rgba tokens,',
  bundledFonts.length, 'fonts,',
  sortedAssets.length, 'assets (' + sortedSVGMeta.length + ' SVGs)'
)
