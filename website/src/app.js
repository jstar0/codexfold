(() => {
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches

  // Hero: press the menu-bar item, open the popover, then fold the log backdrop.
  const stage = document.querySelector('.stage')
  if (stage) {
    if (reduce) {
      stage.classList.add('open', 'folded')
    } else {
      setTimeout(() => stage.classList.add('open'), 450)
      setTimeout(() => stage.classList.add('folded'), 1350)
    }
  }

  const viz = document.querySelector('.viz')
  if (viz) {
    const button = viz.querySelector('.toggle')
    const state = viz.querySelector('.viz-state')
    let touched = false
    const set = (folded) => {
      viz.classList.toggle('folded', folded)
      button.textContent = folded ? button.dataset.unfold : button.dataset.fold
      button.setAttribute('aria-pressed', String(folded))
      state.textContent = folded ? state.dataset.after : state.dataset.before
    }
    button.addEventListener('click', () => {
      touched = true
      set(!viz.classList.contains('folded'))
    })
    if (reduce) {
      set(true)
    } else if ('IntersectionObserver' in window) {
      // Fold once, the first time the illustration is on screen.
      const observer = new IntersectionObserver((entries) => {
        if (!entries.some((entry) => entry.isIntersecting)) return
        observer.disconnect()
        setTimeout(() => { if (!touched) set(true) }, 700)
      }, { threshold: 0.5 })
      observer.observe(viz)
    }
  }

  document.querySelectorAll('.copy').forEach((button) => {
    button.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(button.dataset.copy)
      } catch {
        return
      }
      const label = button.textContent
      button.textContent = button.dataset.done
      setTimeout(() => { button.textContent = label }, 1600)
    })
  })

  document.querySelectorAll('[data-lang]').forEach((link) => {
    link.addEventListener('click', () => {
      try { localStorage.setItem('cf-lang', link.dataset.lang) } catch {}
    })
  })

  const menu = document.querySelector('.lang')
  if (menu) {
    document.addEventListener('click', (event) => {
      if (!menu.contains(event.target)) menu.open = false
    })
    document.addEventListener('keydown', (event) => {
      if (event.key !== 'Escape' || !menu.open) return
      menu.open = false
      menu.querySelector('summary').focus()
    })
  }
})()
