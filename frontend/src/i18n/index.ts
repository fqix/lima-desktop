import { useSyncExternalStore } from 'react'
import { en } from './en'
import { zh, type Messages } from './zh'

export type { LocalizedText, Messages } from './zh'

// The language the UI is actually shown in.
export type Locale = 'zh' | 'en'
// What the user chose: follow the system, or one fixed language.
export type Language = Locale | 'system'

// Each language is shown in its own spelling, whatever the UI language is.
export const LANGUAGE_NAMES: Record<Locale, string> = { zh: '中文', en: 'English' }

const STORAGE_KEY = 'lima-desktop.language'
const DICTIONARIES: Record<Locale, Messages> = { zh, en }

interface State {
  language: Language
  locale: Locale
}

// The system language: the first one we know in the order of preference the browser gives, or
// English when we know none of them.
function systemLocale(): Locale {
  const tags = navigator.languages?.length ? navigator.languages : [navigator.language]
  for (const tag of tags) {
    const lower = (tag ?? '').toLowerCase()
    if (lower.startsWith('zh')) {
      return 'zh'
    }
    if (lower.startsWith('en')) {
      return 'en'
    }
  }
  return 'en'
}

function storedLanguage(): Language {
  try {
    const value = localStorage.getItem(STORAGE_KEY)
    if (value === 'zh' || value === 'en') {
      return value
    }
  } catch {
    // When local storage cannot be read (for example it is disabled), follow the system.
  }
  return 'system'
}

function resolve(language: Language): State {
  return { language, locale: language === 'system' ? systemLocale() : language }
}

let state = resolve(storedLanguage())
const listeners = new Set<() => void>()

function apply(next: State) {
  state = next
  document.documentElement.lang = next.locale === 'zh' ? 'zh-CN' : 'en'
  for (const listener of listeners) {
    listener()
  }
}

apply(state)

// When following the system, the UI changes with the system language.
window.addEventListener('languagechange', () => {
  if (state.language === 'system' && systemLocale() !== state.locale) {
    apply(resolve('system'))
  }
})

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

// Switches the language and remembers the choice; choosing "follow the system" clears the
// record.
export function setLanguage(language: Language) {
  try {
    if (language === 'system') {
      localStorage.removeItem(STORAGE_KEY)
    } else {
      localStorage.setItem(STORAGE_KEY, language)
    }
  } catch {
    // Failing to store it does not affect this switch.
  }
  apply(resolve(language))
}

// The messages of the current language, for code outside components (for example notices).
// Components use useMessages, which re-renders them when the language changes.
export function messages(): Messages {
  return DICTIONARIES[state.locale]
}

export function useMessages(): Messages {
  return DICTIONARIES[useSyncExternalStore(subscribe, () => state.locale)]
}

// The language the user chose (possibly "follow the system"), for the language menu.
export function useLanguage(): Language {
  return useSyncExternalStore(subscribe, () => state.language)
}

// Looks up the message for a value given by the backend in a table; a value that is not found
// is shown as it is.
export function lookup(table: Record<string, string>, key: string): string {
  return table[key] ?? key
}
