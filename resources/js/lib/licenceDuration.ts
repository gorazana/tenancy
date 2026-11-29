/** Calendar preview only. The application use case calculates the stored end. */
export function licenceEnd(start: string, unit: string, count: string): string {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(start) || !/^\+?\d+$/.test(count)) return ''
  const at = new Date(`${start}T00:00:00Z`)
  const amount = Number(count)
  if (!Number.isFinite(at.getTime()) || at.toISOString().slice(0, 10) !== start || !Number.isSafeInteger(amount) || amount < 1) return ''
  if (unit === 'months' && [1, 3, 6, 12].includes(amount)) {
    const day = at.getUTCDate()
    at.setUTCDate(1)
    at.setUTCMonth(at.getUTCMonth() + amount)
    const last = new Date(at)
    last.setUTCMonth(last.getUTCMonth() + 1)
    last.setUTCDate(0)
    at.setUTCDate(Math.min(day, last.getUTCDate()))
  } else if (unit === 'days' && amount <= 3660000) {
    at.setUTCDate(at.getUTCDate() + amount)
  } else return ''
  if (!Number.isFinite(at.getTime()) || at.getUTCFullYear() > 9999 || at.getUTCFullYear() < 1) return ''
  return at.toISOString().slice(0, 10)
}

/** Existing bounded windows reopen as an exact day count, preserving their end. */
export function licenceDays(start: string, end: string): string {
  const days = (Date.parse(`${end}T00:00:00Z`) - Date.parse(`${start}T00:00:00Z`)) / 86400000
  return Number.isInteger(days) && days > 0 ? String(days) : ''
}
