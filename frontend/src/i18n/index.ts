import { useSyncExternalStore } from 'react'
import { en } from './en'
import { zh, type Messages } from './zh'

export type { LocalizedText, Messages } from './zh'

// 界面实际使用的语言。
export type Locale = 'zh' | 'en'
// 用户的选择：跟随系统，或者固定为某一种语言。
export type Language = Locale | 'system'

// 各语言用它自己的写法显示，不随界面语言变化。
export const LANGUAGE_NAMES: Record<Locale, string> = { zh: '中文', en: 'English' }

const STORAGE_KEY = 'lima-desktop.language'
const DICTIONARIES: Record<Locale, Messages> = { zh, en }

interface State {
  language: Language
  locale: Locale
}

// 系统语言：按浏览器给出的偏好顺序取第一个认识的；都不认识时用英文。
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
    // 读不了本地存储（例如被禁用）时按跟随系统处理。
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

// 跟随系统时，系统语言变了界面也跟着变。
window.addEventListener('languagechange', () => {
  if (state.language === 'system' && systemLocale() !== state.locale) {
    apply(resolve('system'))
  }
})

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

// 切换语言并记住这个选择；选"跟随系统"时清掉记录。
export function setLanguage(language: Language) {
  try {
    if (language === 'system') {
      localStorage.removeItem(STORAGE_KEY)
    } else {
      localStorage.setItem(STORAGE_KEY, language)
    }
  } catch {
    // 存不下来也不影响这一次的切换。
  }
  apply(resolve(language))
}

// 当前语言的文案。给不在组件里的代码用（例如提示框）；组件里用 useMessages，语言切换时才会重新渲染。
export function messages(): Messages {
  return DICTIONARIES[state.locale]
}

export function useMessages(): Messages {
  return DICTIONARIES[useSyncExternalStore(subscribe, () => state.locale)]
}

// 用户选的语言（可能是"跟随系统"），用于语言切换菜单。
export function useLanguage(): Language {
  return useSyncExternalStore(subscribe, () => state.language)
}

// 在文案表里按后端给的取值查文案，查不到时原样显示这个取值。
export function lookup(table: Record<string, string>, key: string): string {
  return table[key] ?? key
}
