<template>
  <component
    :is="iconComponent"
    :size="size"
    :weight="resolvedWeight"
    aria-hidden="true"
    focusable="false"
    class="app-icon"
  />
</template>

<script setup>
import { computed, normalizeClass, useAttrs } from 'vue'
import {
  PhArrowLeft,
  PhArrowRight,
  PhArrowUp,
  PhArrowUpRight,
  PhArrowsClockwise,
  PhArrowsOut,
  PhBell,
  PhBookOpen,
  PhCalendar,
  PhCaretDown,
  PhCaretRight,
  PhChatCircle,
  PhChatText,
  PhChartLine,
  PhCheck,
  PhClock,
  PhCircle,
  PhCopy,
  PhCreditCard,
  PhDeviceMobile,
  PhDeviceTablet,
  PhDevices,
  PhDownloadSimple,
  PhDotsSixVertical,
  PhDotsThree,
  PhEnvelope,
  PhEye,
  PhFile,
  PhFileText,
  PhGearSix,
  PhGift,
  PhHeadset,
  PhHouseSimple,
  PhHourglass,
  PhImage,
  PhLaptop,
  PhLifebuoy,
  PhLightning,
  PhLink,
  PhList,
  PhLock,
  PhMagnifyingGlass,
  PhMegaphone,
  PhMinus,
  PhMonitor,
  PhPaperPlaneTilt,
  PhPath,
  PhPause,
  PhPencilSimple,
  PhPercent,
  PhPlay,
  PhPlus,
  PhPlusCircle,
  PhPlusSquare,
  PhQuestion,
  PhReceipt,
  PhRobot,
  PhShield,
  PhShieldCheck,
  PhShieldSlash,
  PhSignOut,
  PhSlidersHorizontal,
  PhSquaresFour,
  PhSpeakerHigh,
  PhSpeakerSlash,
  PhSpinnerGap,
  PhStar,
  PhTag,
  PhTerminalWindow,
  PhTelevision,
  PhTrash,
  PhUploadSimple,
  PhUser,
  PhUserCircle,
  PhUsersThree,
  PhVideo,
  PhWarningCircle,
  PhGlobeHemisphereWest,
  PhWifiHigh,
  PhX,
  PhAppleLogo,
  PhAndroidLogo,
  PhWindowsLogo,
} from '@phosphor-icons/vue'

const props = defineProps({
  name: { type: String, required: true },
  size: { type: [Number, String], default: 20 },
  stroke: { type: [Number, String], default: 1.75 },
  weight: { type: String, default: '' },
})

const attrs = useAttrs()

// Keep the existing icon names used across the app; render them with the
// matching, tree-shaken Phosphor Vue components.
const icons = {
  play: PhPlay,
  pause: PhPause,
  video: PhVideo,
  expand: PhArrowsOut,
  volume: PhSpeakerHigh,
  'volume-off': PhSpeakerSlash,
  grid: PhSquaresFour,
  'dots-six-vertical': PhDotsSixVertical,
  users: PhUsersThree,
  settings: PhGearSix,
  chart: PhChartLine,
  menu: PhList,
  logout: PhSignOut,
  edit: PhPencilSimple,
  tag: PhTag,
  send: PhPaperPlaneTilt,
  clock: PhClock,
  eye: PhEye,
  link: PhLink,
  upload: PhUploadSimple,
  image: PhImage,
  robot: PhRobot,
  megaphone: PhMegaphone,
  more: PhDotsThree,
  bell: PhBell,
  'chevron-down': PhCaretDown,
  search: PhMagnifyingGlass,
  circle: PhCircle,
  home: PhHouseSimple,
  sliders: PhSlidersHorizontal,
  'user-circle': PhUserCircle,
  lifebuoy: PhLifebuoy,
  shield: PhShield,
  'shield-check': PhShieldCheck,
  'shield-off': PhShieldSlash,
  gift: PhGift,
  hourglass: PhHourglass,
  lock: PhLock,
  'credit-card': PhCreditCard,
  download: PhDownloadSimple,
  'download-simple': PhDownloadSimple,
  zap: PhLightning,
  devices: PhDevices,
  smartphone: PhDeviceMobile,
  tablet: PhDeviceTablet,
  laptop: PhLaptop,
  monitor: PhMonitor,
  tv: PhTelevision,
  copy: PhCopy,
  check: PhCheck,
  x: PhX,
  'chevron-right': PhCaretRight,
  'arrow-right': PhArrowRight,
  arrow: PhArrowRight,
  'arrow-left': PhArrowLeft,
  'arrow-up': PhArrowUp,
  'arrow-up-right': PhArrowUpRight,
  plus: PhPlus,
  minus: PhMinus,
  'plus-circle': PhPlusCircle,
  'plus-square': PhPlusSquare,
  trash: PhTrash,
  mail: PhEnvelope,
  'file-text': PhFileText,
  file: PhFile,
  message: PhChatCircle,
  chat: PhChatText,
  help: PhQuestion,
  headset: PhHeadset,
  alert: PhWarningCircle,
  refresh: PhArrowsClockwise,
  spinner: PhSpinnerGap,
  percent: PhPercent,
  star: PhStar,
  calendar: PhCalendar,
  receipt: PhReceipt,
  terminal: PhTerminalWindow,
  wifi: PhWifiHigh,
  globe: PhGlobeHemisphereWest,
  book: PhBookOpen,
  route: PhPath,
  user: PhUser,
  'apple-logo': PhAppleLogo,
  'android-logo': PhAndroidLogo,
  'windows-logo': PhWindowsLogo,
}

const aliases = {
  'arrow-square-out': 'arrow-up-right',
  'arrow-up-right': 'arrow-up-right',
  'download-simple': 'download-simple',
  'magnifying-glass': 'search',
  'question-mark': 'help',
  'caret-down': 'chevron-down',
  'caret-right': 'chevron-right',
  'dots-six-vertical': 'dots-six-vertical',
  'dots-three': 'more',
  'gear-six': 'settings',
  'paper-plane-tilt': 'send',
  'clock-counter-clockwise': 'refresh',
  'upload-simple': 'upload',
  'file-text': 'file-text',
  'check-circle': 'check',
  'warning-circle': 'alert',
  'users-three': 'users',
  'lifebuoy': 'lifebuoy',
}

const resolvedName = computed(() => {
  const raw = props.name.startsWith('ph-') ? props.name.slice(3) : props.name
  return aliases[raw] || raw
})
const iconComponent = computed(() => icons[resolvedName.value] || PhCircle)
const resolvedWeight = computed(() => {
  if (props.weight) return props.weight
  const classes = normalizeClass(attrs.class).split(/\s+/)
  if (classes.includes('ph-fill')) return 'fill'
  if (classes.includes('ph-duotone')) return 'duotone'
  if (classes.includes('ph-light')) return 'light'
  if (classes.includes('ph-thin')) return 'thin'
  if (classes.includes('ph-bold')) return 'bold'
  const stroke = Number(props.stroke)
  if (Number.isFinite(stroke) && stroke <= 1.5) return 'light'
  if (Number.isFinite(stroke) && stroke >= 2.1) return 'bold'
  return 'regular'
})
</script>

<style scoped>
.app-icon {
  flex: none;
  display: inline-block;
  vertical-align: middle;
}
</style>
