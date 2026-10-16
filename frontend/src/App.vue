<script setup lang="ts">
import { NConfigProvider, NMessageProvider, NDialogProvider, zhCN, dateZhCN, type GlobalThemeOverrides } from 'naive-ui'

const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#2563eb',
    primaryColorHover: '#1d4ed8',
    primaryColorPressed: '#1e40af',
    primaryColorSuppl: '#2563eb',
    successColor: '#16a34a',
    warningColor: '#d97706',
    errorColor: '#dc2626',
    infoColor: '#6b7280',
    bodyColor: '#f8fafc',
    cardColor: '#ffffff',
    modalColor: '#ffffff',
    popoverColor: '#ffffff',
    tableColor: '#ffffff',
    inputColor: '#ffffff',
    actionColor: '#f8fafc',
    hoverColor: '#f1f5f9',
    borderRadius: '8px',
    borderRadiusSmall: '6px',
    fontSize: '13.5px',
    textColorBase: '#111827',
    textColor1: '#111827',
    textColor2: '#4b5563',
    textColor3: '#6b7280',
    borderColor: '#e5e7eb',
    dividerColor: '#f3f4f6',
  },
  Card: {
    borderRadius: '12px',
    borderColor: '#e5e7eb',
    boxShadow: '0 1px 2px rgba(16,24,40,.04)',
    titleFontSizeMedium: '15px',
    titleFontWeight: '600',
    paddingMedium: '18px 22px',
  },
  Button: {
    borderRadiusMedium: '8px',
    fontWeight: '500',
  },
  DataTable: {
    borderRadius: '12px',
    thColor: '#f9fafb',
    thTextColor: '#4b5563',
    thFontWeight: '600',
    tdColorHover: '#f9fafb',
    borderColor: '#f3f4f6',
  },
  Menu: {
    borderRadius: '8px',
    itemColorActive: '#eff6ff',
    itemTextColorActive: '#1d4ed8',
    itemIconColorActive: '#1d4ed8',
    itemColorActiveHover: '#eff6ff',
    itemTextColorActiveHover: '#1d4ed8',
    itemIconColorActiveHover: '#1d4ed8',
  },
  Tag: {
    borderRadius: '6px',
    fontWeight: '500',
  },
  Modal: {
    borderRadius: '12px',
  },
  Dialog: {
    borderRadius: '12px',
  },
  Input: {
    borderRadius: '8px',
  },
  Dropdown: {
    borderRadius: '10px',
  },
  Popover: {
    borderRadius: '10px',
  },
}
</script>

<template>
  <n-config-provider :locale="zhCN" :date-locale="dateZhCN" :theme-overrides="themeOverrides">
    <n-message-provider>
      <n-dialog-provider>
        <router-view />
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>
