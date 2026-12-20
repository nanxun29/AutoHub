import test from 'node:test';
import assert from 'node:assert/strict';
import {testOCR} from '../src/pages/ocrPreview.ts';
test('OCR preview preserves priority, signs, grouping and decimal precision',()=>{
  const rules=[{op:'gt',value:'9007199254740992'},{op:'ge',value:'1200.50'},{op:'lt',value:'-0.04'},{op:'regex',value:'^余额'}];
  assert.equal(testOCR('9007199254740993',rules),0);
  assert.equal(testOCR('余额 1,200.50 元',rules),1);
  assert.equal(testOCR('-0.05 / 2000',rules),2);
  assert.equal(testOCR('余额未知',rules),3);
  assert.equal(testOCR('未知',rules),-1);
  assert.throws(()=>testOCR('未知',[{op:'regex',value:'['}]));
});
