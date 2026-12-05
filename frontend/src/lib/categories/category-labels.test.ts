import { describe, expect, it } from 'vitest';
import type { CategoryResponse } from '#lib/api/categories.ts';
import { categoryAncestors } from './category-labels.ts';

const category = (id: number, type: 'income' | 'expense', parent?: number) =>
  ({ id, category_type: type, parent_category_id: parent }) as CategoryResponse;

describe('category ancestors ([#19](https://github.com/Rekenraam/rekenraam/issues/19) breadcrumbs)', () => {
  const ids = (target: CategoryResponse, all: CategoryResponse[]) =>
    categoryAncestors(target, new Map(all.map(item => [item.id, item]))).map(item => item.id);

  it('lists ancestors outermost first', () => {
    const all = [category(1, 'expense'), category(2, 'expense', 1), category(3, 'expense', 2)];
    expect(ids(all[2]!, all)).toEqual([1, 2]);
    expect(ids(all[0]!, all)).toEqual([]);
  });

  it('stops at a parent of another type, a missing parent and a cycle', () => {
    const all = [category(1, 'income'), category(2, 'expense', 1), category(3, 'expense', 9), category(4, 'expense', 5), category(5, 'expense', 4)];
    expect(ids(all[1]!, all)).toEqual([]);
    expect(ids(all[2]!, all)).toEqual([]);
    expect(ids(all[3]!, all)).toEqual([5]);
  });
});
