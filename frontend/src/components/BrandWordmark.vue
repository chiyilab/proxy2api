<template>
  <!-- proxy2api 字标：手写笔画,「proxy」深靛墨,「2api」靛蓝→薄荷渐变,i 点珊瑚 -->
  <svg
    :height="height"
    :width="(height * 448) / 136"
    viewBox="0 -24 448 136"
    fill="none"
    role="img"
    aria-label="proxy2api"
    class="wm"
    :class="{ dark }"
  >
    <defs>
      <linearGradient id="wm-g" x1="250" y1="80" x2="405" y2="20" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#6B79FF" />
        <stop offset="1" stop-color="#66E3CD" />
      </linearGradient>
    </defs>
    <g transform="skewX(-10) translate(18 0)">
      <g fill="none" stroke-width="15" stroke-linecap="round" stroke-linejoin="round">
        <!-- proxy -->
        <g class="wm-ink">
          <path d="M33 48 C31 62 29 80 31 98 M33 52 C45 42 59 48 59 62 C59 76 45 82 35 74" />
          <path d="M84 50 C82 62 80 72 82 78 M84 54 C90 44 100 42 106 46" />
          <path d="M128 50 C116 48 110 58 112 68 C114 78 126 80 134 72 C142 64 140 52 128 50" />
          <path d="M158 46 C164 56 176 66 184 76 M184 46 C176 58 164 66 156 76" />
          <path d="M200 42 C204 60 208 70 216 72 C226 74 232 52 234 40 M216 72 C212 84 206 96 196 100" />
        </g>
        <!-- 2api -->
        <g stroke="url(#wm-g)">
          <path d="M264 42 C270 29 286 29 288 41 C290 52 278 62 266 73 L262 78 L290 78" />
          <path d="M320 52 C310 42 297 46 297 61 C297 74 309 80 319 72 M325 46 C324 58 322 69 325 77 C328 82 334 77 337 71" />
          <path d="M347 48 C345 62 343 80 345 98 M347 52 C359 42 373 48 373 62 C373 76 359 82 349 74" />
          <path d="M385 44 C380 60 377 72 381 80 C385 86 395 76 399 68" />
        </g>
        <circle cx="390" cy="22" r="9.5" fill="#FF9B8B" stroke="none" />
      </g>
    </g>
  </svg>
</template>

<script setup>
// dark=true 用于深色背景（登录页品牌栏），proxy 部分笔画反白
defineProps({
  height: { type: [Number, String], default: 30 },
  dark: { type: Boolean, default: false },
})
</script>

<style scoped>
.wm { display: block; }
.wm-ink { stroke: #242143; }
.wm.dark .wm-ink { stroke: #eceafc; }
</style>
