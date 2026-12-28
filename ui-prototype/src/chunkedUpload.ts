import { api, json } from './api';

export type ChunkedUploadResult = {
  uploadId: string;
  size: number;
  sha256: string;
  filename: string;
};

const DEFAULT_CHUNK_SIZE = 2 * 1024 * 1024; // 2 MiB
const MAX_RETRIES = 3;

export async function uploadFileChunked(
  file: File,
  options?: {
    chunkSize?: number;
    onProgress?: (percent: number, uploadedBytes: number, totalBytes: number) => void;
    signal?: AbortSignal;
  },
): Promise<ChunkedUploadResult> {
  const chunkSize = options?.chunkSize ?? DEFAULT_CHUNK_SIZE;
  const init = await api<{ uploadId: string; chunkSize: number; totalChunks: number }>(
    '/uploads/init',
    {
      ...json('POST', {
        filename: file.name,
        totalSize: file.size,
        chunkSize,
      }),
      signal: options?.signal,
    },
  );

  const effectiveChunkSize = init.chunkSize || chunkSize;
  const totalChunks = init.totalChunks;
  let uploadedBytes = 0;

  try {
    for (let index = 0; index < totalChunks; index++) {
      if (options?.signal?.aborted) {
        throw new Error('上传已取消');
      }
      const start = index * effectiveChunkSize;
      const end = Math.min(file.size, start + effectiveChunkSize);
      const blob = file.slice(start, end);

      let lastErr: unknown;
      for (let attempt = 1; attempt <= MAX_RETRIES; attempt++) {
        try {
          await api(`/uploads/${encodeURIComponent(init.uploadId)}/chunks/${index}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/octet-stream' },
            body: blob,
            signal: options?.signal,
          });
          lastErr = undefined;
          break;
        } catch (err) {
          lastErr = err;
          if (options?.signal?.aborted || attempt === MAX_RETRIES) {
            throw err;
          }
          await new Promise((r) => window.setTimeout(r, 400 * attempt));
        }
      }
      if (lastErr) throw lastErr;

      uploadedBytes = end;
      const percent = file.size > 0 ? Math.min(99, Math.round((uploadedBytes / file.size) * 100)) : 99;
      options?.onProgress?.(percent, uploadedBytes, file.size);
    }

    const done = await api<ChunkedUploadResult>(
      `/uploads/${encodeURIComponent(init.uploadId)}/complete`,
      {
        method: 'POST',
        signal: options?.signal,
      },
    );
    options?.onProgress?.(100, file.size, file.size);
    return done;
  } catch (err) {
    void api(`/uploads/${encodeURIComponent(init.uploadId)}`, { method: 'DELETE' }).catch(() => {});
    throw err;
  }
}
