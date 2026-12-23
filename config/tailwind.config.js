/** @type {import('tailwindcss').Config} */
module.exports = {
  darkMode: 'class',
  content: ['./src/renderer/index.html', './src/renderer/src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      keyframes: {
        'chat-in': { from: { opacity: '0', transform: 'translateY(8px) scale(0.99)' }, to: { opacity: '1', transform: 'none' } },
        'title-flash': { '0%': { backgroundColor: 'hsl(var(--primary) / 0.35)' }, '100%': { backgroundColor: 'transparent' } },
        hubprogress: { '0%': { left: '-33%' }, '100%': { left: '100%' } }
      },
      animation: { 'chat-in': 'chat-in 260ms ease-out', 'title-flash': 'title-flash 1.2s ease-out' },
      colors: {
        border: 'hsl(var(--border))', input: 'hsl(var(--input))', ring: 'hsl(var(--ring))',
        background: 'hsl(var(--background))', foreground: 'hsl(var(--foreground))',
        panel: 'hsl(var(--panel))',
        popover: { DEFAULT: 'hsl(var(--panel))', foreground: 'hsl(var(--foreground))' },
        primary: { DEFAULT: 'hsl(var(--primary))', foreground: 'hsl(var(--primary-foreground))' },
        secondary: { DEFAULT: 'hsl(var(--secondary))', foreground: 'hsl(var(--secondary-foreground))' },
        muted: { DEFAULT: 'hsl(var(--muted))', foreground: 'hsl(var(--muted-foreground))' },
        accent: { DEFAULT: 'hsl(var(--accent))', foreground: 'hsl(var(--accent-foreground))' },
        destructive: { DEFAULT: 'hsl(var(--destructive))', foreground: 'hsl(var(--destructive-foreground))' },
        success: 'hsl(var(--success))', warning: 'hsl(var(--warning))'
      },
      borderRadius: { lg: 'var(--radius)', md: 'calc(var(--radius) - 2px)', sm: 'calc(var(--radius) - 4px)' },
      fontFamily: { mono: ['"JetBrains Mono"', 'Menlo', 'monospace'] }
    }
  },
  plugins: []
}
