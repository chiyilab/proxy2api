<script setup lang="ts">
import { NConfigProvider, NMessageProvider, NDialogProvider, zhCN, dateZhCN, type GlobalThemeOverrides } from 'naive-ui'

const themeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: '#6b79ff',
    primaryColorHover: '#5a68f5',
    primaryColorPressed: '#4c58dd',
    primaryColorSuppl: '#6b79ff',
    successColor: '#14a97f',
    warningColor: '#c26719',
    errorColor: '#d0453a',
    infoColor: '#5560e8',
    bodyColor: '#e9e7fb',
    cardColor: '#ffffff',
    modalColor: '#f4f3ff',
    popoverColor: '#ffffff',
    tableColor: '#ffffff',
    inputColor: '#ffffff',
    actionColor: '#f0effc',
    hoverColor: '#ecebfa',
    borderRadius: '12px',
    borderRadiusSmall: '8px',
    fontSize: '13.5px',
    textColorBase: '#242143',
    textColor1: '#242143',
    textColor2: '#46436e',
    textColor3: '#6f6c96',
    borderColor: '#dcdaf0',
    dividerColor: '#e8e7f5',
  },
  Card: {
    borderRadius: '20px',
    borderColor: '#dcdaf0',
    boxShadow: '0 4px 14px rgba(71,54,120,.08)',
    titleFontSizeMedium: '15px',
    titleFontWeight: '600',
    paddingMedium: '18px 22px',
  },
  Button: {
    borderRadiusMedium: '10px',
    fontWeight: '600',
  },
  DataTable: {
    borderRadius: '16px',
    thColor: '#f2f1fc',
    thTextColor: '#6f6c96',
    thFontWeight: '600',
    tdColorHover: '#f4f3fe',
    borderColor: '#e8e7f5',
  },
  Menu: {
    borderRadius: '10px',
    itemColorActive: 'rgba(107,121,255,.14)',
    itemTextColorActive: '#4c58dd',
    itemIconColorActive: '#4c58dd',
    itemColorActiveHover: 'rgba(107,121,255,.18)',
    itemTextColorActiveHover: '#4c58dd',
    itemIconColorActiveHover: '#4c58dd',
  },
  Tag: {
    borderRadius: '999px',
    fontWeight: '600',
  },
  Modal: {
    borderRadius: '20px',
  },
  Dialog: {
    borderRadius: '20px',
  },
  Input: {
    borderRadius: '10px',
  },
  Dropdown: {
    borderRadius: '14px',
  },
  Popover: {
    borderRadius: '14px',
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
