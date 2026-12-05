import colors from 'tailwindcss/colors'

/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  // Always the light theme (white page), whatever the device's dark-mode
  // setting: dark: classes only apply under a .dark class, which is never set.
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        // One brand colour for everything interactive: buttons, selection,
        // the current step, links.
        brand: colors.blue,
      },
      fontFamily: {
        sans: ['Inter', 'ui-sans-serif', 'system-ui', 'sans-serif'],
        mono: ['"JetBrains Mono"', 'ui-monospace', 'monospace'],
      },
      boxShadow: {
        card: '0 1px 2px rgb(15 23 42 / 0.04), 0 1px 3px rgb(15 23 42 / 0.06)',
        lift: '0 4px 12px rgb(15 23 42 / 0.08)',
      },
    },
  },
  plugins: [],
}
