import { describe, expect, it } from 'vitest'
import { licenceEnd } from './licenceDuration'

describe('licence calendar preview', () => {
  it.each([
    ['2027-01-31', 'months', '1', '2027-02-28'],
    ['2028-01-31', 'months', '1', '2028-02-29'],
    ['2028-02-29', 'months', '12', '2029-02-28'],
    ['2027-11-30', 'months', '3', '2028-02-29'],
    ['2027-08-31', 'months', '6', '2028-02-29'],
    ['2028-02-28', 'days', '2', '2028-03-01'],
    ['2027-12-31', 'days', '1', '2028-01-01'],
    ['2028-01-31', 'days', '01', '2028-02-01'],
  ])('calculates %s plus %s %s', (start, unit, count, end) => {
    expect(licenceEnd(start, unit, count)).toBe(end)
  })
  it.each([
    ['', 'days', '1'], ['2028-02-30', 'days', '1'], ['2028-01-31', 'days', '0'],
    ['2028-01-31', 'days', '-1'], ['2028-01-31', 'months', '2'], ['2028-01-31', 'days', '999999999999999999999'],
    ['9999-12-31', 'months', '1'],
  ])('refuses %s plus %s %s', (start, unit, count) => {
    expect(licenceEnd(start, unit, count)).toBe('')
  })
})
