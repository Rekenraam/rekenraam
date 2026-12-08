import { m } from '#lib/paraglide/messages.js';

/**
 * An option as a listener hears it: invisible format characters (a
 * zero-width space) removed before trimming, accents, case and runs of
 * spacing set aside. Two options with one reading are told apart by nothing
 * a reader can see (bug class 97).
 */
export function optionReading(text: string): string {
  return text.replace(/\p{Cf}/gu, '').normalize('NFD').replace(/\p{M}/gu, '')
    .toLowerCase().replace(/\s+/gu, ' ').trim();
}

/** An object offered in a list: its usual name and what can tell it apart. */
export type OptionIdentity = {
  id: number;
  title: string;
  /** Shown only when the title alone reads like another option's, in this order. */
  details?: readonly (string | undefined)[];
  /** Always ends with its number: a held value whose label must differ from labels already shown. */
  numbered?: boolean;
};

/**
 * One label per option that identifies one object (bug class 97). An option
 * keeps its plain title unless another option reads the same; then it shows
 * its details, and an option that still reads like another ends with its
 * number. A number can itself echo another label, so the check repeats.
 */
export function distinctOptionLabels(options: readonly OptionIdentity[]): Map<number, string> {
  const parts = new Map<number, string[]>(options.map(option => [option.id, []]));
  const label = (option: OptionIdentity) => {
    const shown = parts.get(option.id)!;
    return shown.length ? `${option.title} (${shown.join(' · ')})` : option.title;
  };
  const groups = () => {
    const byReading = new Map<string, OptionIdentity[]>();
    for (const option of options) {
      const reading = optionReading(label(option));
      byReading.set(reading, [...(byReading.get(reading) ?? []), option]);
    }
    return [...byReading.values()].filter(group => group.length > 1);
  };
  const collisions = () => groups().flat();
  // A detail every namesake shares (all of them expenses) tells none apart.
  for (const group of groups()) {
    const shown = group.map(option => (option.details ?? []).filter((detail): detail is string => Boolean(detail?.trim())));
    const shared = (detail: string) => shown.every(details => details.some(other => optionReading(other) === optionReading(detail)));
    group.forEach((option, index) => parts.get(option.id)!.push(...shown[index].filter(detail => !shared(detail))));
  }
  const numbered = new Set<number>();
  for (const option of options.filter(option => option.numbered)) {
    parts.get(option.id)!.push(m.search_object_number({ id: option.id }));
    numbered.add(option.id);
  }
  for (let changed = true; changed;) {
    changed = false;
    for (const option of collisions().filter(option => !numbered.has(option.id))) {
      parts.get(option.id)!.push(m.search_object_number({ id: option.id }));
      numbered.add(option.id);
      changed = true;
    }
  }
  return new Map(options.map(option => [option.id, label(option)]));
}

/**
 * The distinct label of `item` among `list`, the options its list shows.
 * `key` is the ID `identify` gives an item, read without building its
 * identity, so a cached list answers each option without calling `identify`.
 * Labels are worked out once per list (a list is a query's or a derived
 * array, kept while it is unchanged), so a select may call this per option.
 */
export function optionLabelIn<T>(
  cache: WeakMap<readonly T[], Map<number, string>>,
  identify: (list: readonly T[]) => (item: T) => OptionIdentity,
  item: T,
  list: readonly T[] | undefined,
  key: (item: T) => number
): string {
  const id = key(item);
  const labelsOf = (options: readonly T[]) => distinctOptionLabels(options.map(identify(options)));
  const shown = list ?? [];
  let labels = cache.get(shown);
  if (!labels) {
    labels = labelsOf(shown);
    cache.set(shown, labels);
  }
  const known = labels.get(id);
  if (known !== undefined) return known;
  // An item its list does not hold (a held or unavailable current value) is
  // rendered beside the list's own labels, which stay as they are. It is
  // told apart from the list's options, and when its label still reads like
  // one of theirs (an uncoded *Cash* beside the list's only *Cash*), it ends
  // with its number. The list's labels cannot change, so when even that reads
  // like one of them (an option the owner named *Cash (#3)*), the number is
  // added again until no shown label reads the same.
  const expanded = [...shown, item];
  let label = labelsOf(expanded).get(id)!;
  const taken = new Set([...labels.values()].map(optionReading));
  if (!taken.has(optionReading(label))) return label;
  const identities = expanded.map(identify(expanded));
  label = distinctOptionLabels(identities.map(identity => identity.id === id ? { ...identity, numbered: true } : identity)).get(id)!;
  return apartFrom(label, id, labels.values());
}

/**
 * `label` for object `id`, offered beside options whose labels are `shown`
 * and cannot change: unchanged when it reads like none of them, else with the
 * object's number added, again if need be, until it does (bug class 97).
 */
export function apartFrom(label: string, id: number, shown: Iterable<string>): string {
  const taken = new Set([...shown].map(optionReading));
  while (taken.has(optionReading(label))) label = `${label} (${m.search_object_number({ id })})`;
  return label;
}
