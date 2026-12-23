import type { Config } from 'tailwindcss'
import plugin from 'tailwindcss/plugin'
import { colors, feedback, fonts, lengths } from './src/design-system/tokens'

const variables = Object.fromEntries(
  Object.entries({ ...colors, ...fonts, ...lengths, feedback }).map(([key, value]) => [
    `--router-${key}`,
    typeof value === 'number' ? `${value}px` : value,
  ]),
)

export default {
  content: ['./src/**/*.{ts,tsx}', './index.html'],
  theme: {
    extend: {
      colors: { router: colors },
      fontFamily: { sans: fonts.font, mono: fonts.mono },
      borderRadius: { control: 'var(--router-radius-control)', panel: 'var(--router-radius-panel)' },
    },
  },
  plugins: [plugin(({ addBase }) => addBase({ ':root': variables }))],
  corePlugins: {
    preflight: false,
  },
} satisfies Config
