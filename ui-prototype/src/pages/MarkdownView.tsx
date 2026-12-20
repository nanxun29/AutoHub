import { CheckOutlined, CopyOutlined } from '@ant-design/icons';
import { Button, Tooltip } from 'antd';
import type { ReactNode } from 'react';
import { Fragment, useState } from 'react';

function isSafeURL(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

function renderInline(text: string, keyPrefix: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  // Order matters: inline code first, then links, bold, strikethrough, italic
  const pattern = /(`[^`\n]+`)|(\[([^\]\n]+)\]\(([^)\s]+)\))|(\*\*([^*\n]+)\*\*)|(~~([^~\n]+)~~)|(\*([^*\n]+)\*)/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let idx = 0;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(<Fragment key={`${keyPrefix}-t-${idx++}`}>{text.slice(lastIndex, match.index)}</Fragment>);
    }
    if (match[1]) {
      nodes.push(<code key={`${keyPrefix}-c-${idx++}`} className="ai-md-inline-code">{match[1].slice(1, -1)}</code>);
    } else if (match[2]) {
      const label = match[3];
      const href = match[4];
      if (isSafeURL(href)) {
        nodes.push(
          <a key={`${keyPrefix}-a-${idx++}`} href={href} target="_blank" rel="noopener noreferrer">
            {label}
          </a>,
        );
      } else {
        nodes.push(<Fragment key={`${keyPrefix}-a-${idx++}`}>{match[2]}</Fragment>);
      }
    } else if (match[5]) {
      nodes.push(<strong key={`${keyPrefix}-b-${idx++}`}>{renderInline(match[6], `${keyPrefix}-b-${idx}`)}</strong>);
    } else if (match[7]) {
      nodes.push(<del key={`${keyPrefix}-s-${idx++}`}>{renderInline(match[8], `${keyPrefix}-s-${idx}`)}</del>);
    } else if (match[9]) {
      nodes.push(<em key={`${keyPrefix}-i-${idx++}`}>{renderInline(match[10], `${keyPrefix}-i-${idx}`)}</em>);
    }
    lastIndex = pattern.lastIndex;
  }

  if (lastIndex < text.length) {
    nodes.push(<Fragment key={`${keyPrefix}-end`}>{text.slice(lastIndex)}</Fragment>);
  }
  return nodes;
}

function CodeBlock({ lang, code }: { lang: string; code: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    void navigator.clipboard?.writeText(code).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    });
  };

  return (
    <div className="ai-md-code-wrap">
      <div className="ai-md-code-header">
        <span>{lang || 'code'}</span>
        <Tooltip title={copied ? '已复制' : '复制代码'}>
          <Button
            size="small"
            type="text"
            icon={copied ? <CheckOutlined /> : <CopyOutlined />}
            onClick={handleCopy}
          />
        </Tooltip>
      </div>
      <pre className="ai-md-pre">
        <code>{code}</code>
      </pre>
    </div>
  );
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  return trimmed.split('|').map((cell) => cell.trim());
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes('|')) return false;
  return /^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?$/.test(trimmed);
}

export default function MarkdownView({ content }: { content: string }) {
  const lines = content.replace(/\r\n/g, '\n').split('\n');
  const blocks: ReactNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Blank line
    if (!line.trim()) {
      i++;
      continue;
    }

    // Fenced code block (also gracefully handles unclosed block while streaming)
    const fenceMatch = line.match(/^```([\w-]*)/);
    if (fenceMatch) {
      const lang = fenceMatch[1] || '';
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !/^```\s*$/.test(lines[i])) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++; // consume closing ```
      blocks.push(<CodeBlock key={`code-${i}`} lang={lang} code={codeLines.join('\n')} />);
      continue;
    }

    // Heading
    const headingMatch = line.match(/^(#{1,4})\s+(.+)$/);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const text = headingMatch[2];
      const key = `h-${i}`;
      if (level === 1) blocks.push(<h1 key={key}>{renderInline(text, key)}</h1>);
      else if (level === 2) blocks.push(<h2 key={key}>{renderInline(text, key)}</h2>);
      else if (level === 3) blocks.push(<h3 key={key}>{renderInline(text, key)}</h3>);
      else blocks.push(<h4 key={key}>{renderInline(text, key)}</h4>);
      i++;
      continue;
    }

    // Horizontal rule
    if (/^(\*{3,}|-{3,}|_{3,})\s*$/.test(line.trim())) {
      blocks.push(<hr key={`hr-${i}`} />);
      i++;
      continue;
    }

    // Blockquote
    if (/^\s*>\s?/.test(line)) {
      const quoteLines: string[] = [];
      const start = i;
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        quoteLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      blocks.push(
        <blockquote key={`bq-${start}`}>
          {quoteLines.map((ql, idx) => (
            <p key={`bq-${start}-${idx}`}>{renderInline(ql, `bq-${start}-${idx}`)}</p>
          ))}
        </blockquote>,
      );
      continue;
    }

    // Table
    if (line.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const start = i;
      const headers = splitTableRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes('|')) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      blocks.push(
        <div key={`tbl-${start}`} className="ai-md-table-wrap">
          <table>
            <thead>
              <tr>
                {headers.map((h, ci) => (
                  <th key={`th-${start}-${ci}`}>{renderInline(h, `th-${start}-${ci}`)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, ri) => (
                <tr key={`tr-${start}-${ri}`}>
                  {headers.map((_, ci) => (
                    <td key={`td-${start}-${ri}-${ci}`}>
                      {renderInline(row[ci] ?? '', `td-${start}-${ri}-${ci}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const start = i;
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ''));
        i++;
      }
      blocks.push(
        <ul key={`ul-${start}`}>
          {items.map((item, idx) => (
            <li key={`ul-${start}-${idx}`}>{renderInline(item, `ul-${start}-${idx}`)}</li>
          ))}
        </ul>,
      );
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const start = i;
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ''));
        i++;
      }
      blocks.push(
        <ol key={`ol-${start}`}>
          {items.map((item, idx) => (
            <li key={`ol-${start}-${idx}`}>{renderInline(item, `ol-${start}-${idx}`)}</li>
          ))}
        </ol>,
      );
      continue;
    }

    // Paragraph (collect contiguous plain lines)
    const start = i;
    const paraLines: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() &&
      !/^```/.test(lines[i]) &&
      !/^#{1,4}\s+.+$/.test(lines[i]) &&
      !/^\s*>\s?/.test(lines[i]) &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+\.\s+/.test(lines[i]) &&
      !/^(\*{3,}|-{3,}|_{3,})\s*$/.test(lines[i].trim())
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    // Incomplete streaming markers must never stall the outer loop.
    if (i === start) paraLines.push(lines[i++]);
    blocks.push(
      <p key={`p-${start}`}>
        {paraLines.map((pl, idx) => (
          <Fragment key={`p-${start}-${idx}`}>
            {idx > 0 && <br />}
            {renderInline(pl, `p-${start}-${idx}`)}
          </Fragment>
        ))}
      </p>,
    );
  }

  return <div className="ai-md">{blocks}</div>;
}
