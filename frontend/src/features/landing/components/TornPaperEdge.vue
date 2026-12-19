<template>
  <svg
    class="rw-torn-edge"
    viewBox="0 0 1000 90"
    preserveAspectRatio="none"
    aria-hidden="true"
  >
    <defs>
      <filter
        :id="filterId"
        x="-2%"
        y="-30%"
        width="104%"
        height="170%"
        color-interpolation-filters="sRGB"
      >
        <feTurbulence
          type="fractalNoise"
          baseFrequency="0.012 0.16"
          numOctaves="2"
          :seed="profile.seed"
          result="paper-fibers"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="paper-fibers"
          :scale="profile.scale"
          xChannelSelector="R"
          yChannelSelector="G"
        />
      </filter>
    </defs>
    <path :d="profile.path" fill="currentColor" :filter="`url(#${filterId})`" />
  </svg>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  variant: {
    type: String,
    required: true,
    validator: (value) =>
      ['account', 'setup', 'pricing', 'help', 'final', 'footer'].includes(
        value,
      ),
  },
})

const profiles = {
  account: {
    seed: 11,
    scale: 6,
    path: 'M-20 35 C18 27 35 40 69 29 C105 16 131 38 164 31 C201 20 228 42 264 27 C296 18 326 39 359 30 C399 19 425 40 462 26 C497 17 530 38 563 31 C603 22 632 41 669 27 C706 17 735 37 769 30 C806 22 830 40 866 27 C901 16 936 39 970 25 C993 20 1012 31 1020 27 L1020 100 L-20 100 Z',
  },
  setup: {
    seed: 23,
    scale: 7,
    path: 'M-20 31 C20 38 45 22 81 31 C120 42 145 27 178 34 C217 43 247 20 280 29 C315 38 341 22 377 31 C415 42 442 26 477 34 C516 42 541 19 579 27 C615 35 645 24 681 32 C719 40 744 21 780 29 C819 38 848 24 882 33 C920 43 951 19 985 28 C1002 32 1013 26 1020 24 L1020 100 L-20 100 Z',
  },
  pricing: {
    seed: 37,
    scale: 5,
    path: 'M-20 34 C18 20 43 37 77 32 C111 27 135 43 171 29 C206 15 233 34 270 37 C306 40 332 20 368 28 C404 36 431 43 468 29 C506 15 534 34 570 33 C608 32 633 19 671 29 C709 39 735 42 770 27 C807 12 834 31 871 35 C908 39 936 18 972 30 C994 37 1008 32 1020 25 L1020 100 L-20 100 Z',
  },
  help: {
    seed: 49,
    scale: 7,
    path: 'M-20 30 C16 39 42 24 77 35 C112 46 137 17 172 27 C206 37 232 42 269 30 C306 18 333 25 368 35 C403 45 433 22 467 29 C502 36 528 43 564 30 C600 17 628 26 665 35 C701 44 728 20 764 28 C800 36 827 43 863 29 C899 15 930 26 966 34 C992 40 1007 31 1020 28 L1020 100 L-20 100 Z',
  },
  final: {
    seed: 61,
    scale: 6,
    path: 'M-20 33 C17 25 44 42 81 31 C117 20 145 35 181 28 C218 21 246 44 282 34 C319 24 346 18 382 30 C419 42 447 35 483 25 C519 15 546 34 583 37 C620 40 647 23 683 29 C720 35 748 44 784 32 C820 20 848 24 884 34 C921 44 948 20 984 27 C1001 31 1012 29 1020 25 L1020 100 L-20 100 Z',
  },
  footer: {
    seed: 73,
    scale: 7,
    path: 'M-20 36 C16 21 44 31 79 37 C114 43 139 25 175 31 C211 37 238 45 274 32 C310 19 337 25 373 35 C409 45 437 34 472 27 C507 20 535 40 571 34 C607 28 635 17 671 27 C707 37 735 45 771 32 C807 19 835 28 871 36 C907 44 936 24 971 30 C993 34 1007 27 1020 24 L1020 100 L-20 100 Z',
  },
}

const profile = computed(() => profiles[props.variant])
const filterId = computed(() => `rw-torn-edge-${props.variant}`)
</script>
