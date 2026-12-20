import {testOCR} from './ocrPreview';

self.onmessage = ({data}) => {
  try {
    self.postMessage({indices:data.samples.map((s:string)=>testOCR(s,data.rules))});
  } catch (error) {
    self.postMessage({error:error instanceof Error?error.message:'测试失败'});
  }
};
