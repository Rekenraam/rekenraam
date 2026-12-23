import { describe, expect, it } from 'vitest';
import { getLocale, overwriteGetLocale } from '#lib/paraglide/runtime.js';
import { blockedReason, templatePatch, templateValues, scheduleKeys } from './recurring-model';
import type { RecurringTemplate } from '#lib/api/recurring.ts';

const template: RecurringTemplate = {
 id:1, revision:1, name:'Salary', enabled:true,
 frequency:'monthly', interval_count:1, by_weekday:null, day_of_month:31,
 last_day_of_month:false, month_of_year:null, starts_on:'2026-01-31', ends_on:null,
 max_occurrences:null, lead_days:5, generate_from:'2026-08-30', transaction_kind:'ordinary',
 payee_id:3, payee_name:'Employer', description:'Salary', note_markdown:'Note', tag_ids:[4],
 postings:[
 {line_key:'cash',account_id:1,commodity_id:2,quantity_value:'900719925474099312345',quantity_scale:4,memo:'cash memo'},
 {line_key:'income',account_id:2,commodity_id:2,quantity_value:'-900719925474099312345',quantity_scale:4,memo:'income memo'}
 ], posting_accounts:[], created_at:'2026-08-30T00:00:00Z',updated_at:'2026-08-30T00:00:00Z',archived_at:null,next_due_on:'2026-08-31'
};
describe('recurring shared editor boundary',()=>{
 it('preserves exact postings, tags, payee and notes without saving a transaction',()=>{
  const values=templateValues(template,'2026-08-31');
  const patch=templatePatch({name:'Renamed'},values,template);
  expect(patch.postings).toEqual(template.postings);
  expect(patch.tag_ids).toEqual([4]);expect(patch.payee_id).toBe(3);
  expect(patch.note_markdown).toBe('Note');
 });
 it('omits unchanged schedule fields so an amount edit preserves catch-up',()=>{
  const schedule=Object.fromEntries(scheduleKeys.map(key=>[key,template[key]]));
  const patch=templatePatch(schedule,templateValues(template,'2026-08-31'),template);
  for(const key of scheduleKeys)expect(patch).not.toHaveProperty(key);
 });
 it('sends explicit nulls when changing frequency and clearing limits',()=>{
  const patch=templatePatch({frequency:'weekly',day_of_month:null,by_weekday:2,ends_on:null,max_occurrences:null},templateValues(template,'2026-08-31'),{...template,ends_on:'2027-01-01',max_occurrences:6});
  expect(patch).toMatchObject({frequency:'weekly',day_of_month:null,by_weekday:2,ends_on:null,max_occurrences:null});
 });
});

describe('blocked occurrence reason (#76)',()=>{
 it('names each archived tag in one localized list',()=>{
  const reason=blockedReason({template_archived:false,block_reason:'archived_tag',blocked_tags:[{id:2,name:'Holiday'},{id:1,name:'Travel'}]},'en');
  expect(reason).toContain('archived tags Holiday and Travel');
  expect(reason).toContain('retry this occurrence');
  expect(blockedReason({template_archived:false,block_reason:'archived_tag',blocked_tags:[{id:2,name:'Holiday'}]},'en')).toContain('archived tag Holiday.');
 });
 it('explains a legacy archived-tag block without naming a tag',()=>{
  const reason=blockedReason({template_archived:false,block_reason:'archived_tag',blocked_tags:[]},'en');
  expect(reason).toContain('an archived tag');
  expect(reason).not.toMatch(/Holiday|Travel/);
 });
 // PR 121 review: Russian selects the `one` form at 21, so a singular
 // sentence told the owner to restore "the tag" while naming 21 of them.
 it('words the Russian reason so it reads for any number of tags',()=>{
  const previous=getLocale;
  overwriteGetLocale(()=>'ru');
  try{
   for(const count of [1,2,21]){
    const tags=Array.from({length:count},(_,i)=>({id:i+1,name:`Метка${i+1}`}));
    const reason=blockedReason({template_archived:false,block_reason:'archived_tag',blocked_tags:tags},'ru')!;
    expect(reason,String(count)).toContain('Метка1');
    expect(reason,String(count)).toContain(`Метка${count}`);
    expect(reason,String(count)).toContain('каждую указанную метку');
    expect(reason,String(count)).not.toMatch(/уберите её|указана архивная метка/);
   }
  }finally{overwriteGetLocale(previous);}
 });
 // PR 121 review: an archived template cannot be edited or retried, so its
 // blocked occurrence points to Skip; the recorded cause stays named (#76).
 it('keeps the recorded cause and points an archived template to Skip',()=>{
  const named=blockedReason({template_archived:true,block_reason:'archived_tag',blocked_tags:[{id:2,name:'Holiday'},{id:1,name:'Travel'}]},'en');
  expect(named).toContain('the archived tags Holiday and Travel.');
  expect(named).toContain('Skip this occurrence');
  expect(named).not.toContain('retry this occurrence');
  expect(blockedReason({template_archived:true,block_reason:'archived_tag',blocked_tags:[]},'en')).toMatch(/named an archived tag\. This template is archived/);
  const uncoded=blockedReason({template_archived:true,block_reason:null,blocked_tags:[]},'en');
  expect(uncoded).toMatch(/^This template is archived/);
  expect(uncoded).toContain('Skip this occurrence');
 });
 it('leaves blocks without a code to the generic help',()=>{
  expect(blockedReason({template_archived:false,block_reason:null,blocked_tags:[]},'en')).toBeUndefined();
 });
});
