import React from 'react';
import {ThemeContext, registerTheme} from '@astryxdesign/core/theme';
import {neutralTheme} from '@astryxdesign/theme-neutral/built';

// The pinned package marks this exported context internal; audit it on upgrades.
registerTheme(neutralTheme);
export function ManagementTheme({mode, children}) {
  return <ThemeContext value={{theme: neutralTheme, mode}}>{children}</ThemeContext>;
}
export function hostMode() {
  const mode = document.documentElement.dataset.theme;
  if (mode === 'dark') return 'dark';
  if (mode === 'white' || mode === 'light' || mode == null) return 'light';
  return matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}
