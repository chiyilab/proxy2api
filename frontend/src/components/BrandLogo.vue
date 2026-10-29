<template>
  <!-- proxy2api 吉祥物标识：长春花蓝→薄荷底板 + 深靛小机器人 -->
  <svg
    :width="size"
    :height="size"
    viewBox="0 0 64 64"
    fill="none"
    aria-hidden="true"
    class="brand-logo"
  >
    <defs>
      <linearGradient id="bl-bg" x1="0" y1="0" x2="64" y2="64" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#E5E1FF" />
        <stop offset="1" stop-color="#D8F5EF" />
      </linearGradient>
      <linearGradient id="bl-spark" x1="22" y1="12" x2="40" y2="0" gradientUnits="userSpaceOnUse">
        <stop offset="0" stop-color="#6B79FF" />
        <stop offset="1" stop-color="#66E3CD" />
      </linearGradient>
    </defs>
    <rect width="64" height="64" rx="18" fill="url(#bl-bg)" />
    <g transform="translate(0 3.5)">
      <path d="M14 44 C14 26 24 16 32 16 C40 16 50 26 50 44 C50 49 46 52 41 52 L23 52 C18 52 14 49 14 44Z" fill="#242143" />
      <circle cx="25" cy="33" r="4.6" fill="#fff" />
      <circle cx="39" cy="33" r="4.6" fill="#fff" />
      <circle cx="26.2" cy="33.8" r="2" fill="#242143" />
      <circle cx="40.2" cy="33.8" r="2" fill="#242143" />
      <path d="M26 10 L23 3" stroke="#FF9B8B" stroke-width="3.4" stroke-linecap="round" />
      <path d="M37 9 L39 2" stroke="url(#bl-spark)" stroke-width="3.4" stroke-linecap="round" />
    </g>
  </svg>
</template>

<script setup>
defineProps({ size: { type: [Number, String], default: 30 } })
</script>

<style scoped>
.brand-logo {
  display: block;
  border-radius: 28%;
  box-shadow: 0 6px 16px -8px rgba(15, 23, 42, 0.35);
}
</style>
