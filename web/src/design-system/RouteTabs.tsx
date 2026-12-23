import { useLayoutEffect, useRef, type ReactNode } from 'react'
import { useLocation } from 'react-router-dom'

export default function RouteTabs({ label, className = '', children }: {
  label: string
  className?: string
  children: ReactNode
}) {
  const nav = useRef<HTMLElement>(null)
  const { pathname } = useLocation()

  // Reveal deep links in the tab strip without moving the page vertically.
  useLayoutEffect(() => {
    const strip = nav.current
    const active = strip?.querySelector('a[aria-current="page"]')
    if (!strip || !active) return
    const reveal = () => {
      const bounds = strip.getBoundingClientRect()
      const tab = active.getBoundingClientRect()
      if (tab.left < bounds.left) strip.scrollLeft += tab.left - bounds.left
      else if (tab.right > bounds.right) strip.scrollLeft += tab.right - bounds.right
    }
    reveal()
    const observer = new ResizeObserver(reveal)
    observer.observe(strip)
    return () => observer.disconnect()
  }, [pathname])

  return <nav ref={nav} className={`router-tabs ${className}`} aria-label={label}>{children}</nav>
}
