<script setup lang="ts">
import { NConfigProvider, NMessageProvider, NDialogProvider, zhCN, dateZhCN, type GlobalThemeOverrides } from 'naive-ui'

const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#4f46e5',
    primaryColorHover: '#4338ca',
    primaryColorPressed: '#3730a3',
    primaryColorSuppl: '#4f46e5',
    successColor: '#059669',
    warningColor: '#b45309',
    errorColor: '#dc2626',
    infoColor: '#4f46e5',
    bodyColor: '#f6f7f9',
    cardColor: '#ffffff',
    modalColor: '#ffffff',
    popoverColor: '#ffffff',
    tableColor: '#ffffff',
    inputColor: '#ffffff',
    actionColor: '#f7f8fa',
    hoverColor: '#f4f5f7',
    borderRadius: '10px',
    borderRadiusSmall: '7px',
    fontSize: '13.5px',
    textColorBase: '#18181b',
    textColor1: '#18181b',
    textColor2: '#3f3f46',
    textColor3: '#71717a',
    borderColor: '#e6e8ec',
    dividerColor: '#f0f1f3',
  },
  Card: {
    borderRadius: '14px',
    borderColor: '#e6e8ec',
    boxShadow: '0 1px 3px rgba(16,24,40,.06)',
    titleFontSizeMedium: '15px',
    titleFontWeight: '600',
    paddingMedium: '18px 22px',
  },
  Button: {
    borderRadiusMedium: '8px',
    fontWeight: '600',
  },
  DataTable: {
    borderRadius: '14px',
    thColor: '#f7f8fa',
    thTextColor: '#71717a',
    thFontWeight: '600',
    tdColorHover: '#f7f8fa',
    borderColor: '#f0f1f3',
  },
  Menu: {
    borderRadius: '8px',
    itemColorActive: 'rgba(79,70,229,.08)',
    itemTextColorActive: '#4338ca',
    itemIconColorActive: '#4338ca',
    itemColorActiveHover: 'rgba(79,70,229,.12)',
    itemTextColorActiveHover: '#4338ca',
    itemIconColorActiveHover: '#4338ca',
  },
  Tag: {
    borderRadius: '6px',
    fontWeight: '600',
  },
  Modal: {
    borderRadius: '14px',
  },
  Dialog: {
    borderRadius: '14px',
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
