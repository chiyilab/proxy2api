<template>
  <!-- vivid2api 字标：手写笔画,「vivid」深靛墨,「2api」靛蓝→薄荷渐变,i 点珊瑚 -->
  <svg
    :height="height"
    :width="(height * 448) / 136"
    viewBox="0 -24 448 136"
    fill="none"
    role="img"
    aria-label="vivid2api"
    class="wm"
    :class="{ dark }"
  >
    <defs>
      <linearGradient id="wm-g" x1="200" y1="80" x2="440" y2="20" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#6B79FF" />
        <stop offset="1" stop-color="#66E3CD" />
      </linearGradient>
    </defs>
    <g transform="skewX(-10) translate(18 0)">
      <g fill="none" stroke-width="15" stroke-linecap="round" stroke-linejoin="round">
        <!-- vivid -->
        <g class="wm-ink">
          <path d="M16 40 C20 66 26 80 38 78 C52 75 60 52 66 36" />
          <path d="M84 42 C79 58 76 70 80 78 C84 84 94 74 98 66" />
          <path d="M118 40 C122 66 128 80 140 78 C154 75 162 52 168 36" />
          <path d="M186 42 C181 58 178 70 182 78 C186 84 196 74 200 66" />
          <path d="M258 50 C240 38 214 48 213 66 C212 84 240 84 252 58 M262 10 C256 40 250 62 250 74 C250 84 262 82 270 72" />
        </g>
        <circle cx="89" cy="20" r="9.5" fill="#FF9B8B" stroke="none" />
        <circle cx="191" cy="20" r="9.5" fill="#FF9B8B" stroke="none" />
        <!-- 2api -->
        <g stroke="url(#wm-g)">
          <path d="M294 42 C300 29 316 29 318 41 C320 52 308 62 296 73 L292 78 L320 78" />
          <path d="M350 52 C340 42 327 46 327 61 C327 74 339 80 349 72 M355 46 C354 58 352 69 355 77 C358 82 364 77 367 71" />
          <path d="M377 48 C375 62 373 80 375 98 M377 52 C389 42 403 48 403 62 C403 76 389 82 379 74" />
          <path d="M415 44 C410 60 407 72 411 80 C415 86 425 76 429 68" />
        </g>
        <circle cx="420" cy="22" r="9.5" fill="#FF9B8B" stroke="none" />
      </g>
    </g>
  </svg>
</template>

<script setup>
// dark=true 用于深色背景（登录页品牌栏），vivid 部分笔画反白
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
