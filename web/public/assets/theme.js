try {
  const theme = localStorage.getItem('ov-release-theme')
  if (theme === 'light' || theme === 'dark') {
    document.querySelector('meta[name="color-scheme"]').content = theme
  }
} catch {}
