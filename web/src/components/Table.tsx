import type { ReactNode, ThHTMLAttributes } from 'react';

interface TableProps {
  children: ReactNode;
  /** Accessible caption, visually hidden. */
  caption?: string;
}

export function Table({ children, caption }: TableProps) {
  return (
    <div className="table-wrap">
      <table className="table">
        {caption ? <caption className="sr-only">{caption}</caption> : null}
        {children}
      </table>
    </div>
  );
}

export function THead({ children }: { children: ReactNode }) {
  return <thead>{children}</thead>;
}

export function TBody({ children }: { children: ReactNode }) {
  return <tbody>{children}</tbody>;
}

interface ThProps extends ThHTMLAttributes<HTMLTableCellElement> {
  children?: ReactNode;
}

export function Th({ children, className, ...rest }: ThProps) {
  return (
    <th scope="col" className={className} {...rest}>
      {children}
    </th>
  );
}

interface TdProps {
  children?: ReactNode;
  className?: string;
  colSpan?: number;
}

export function Td({ children, className, colSpan }: TdProps) {
  return (
    <td className={className} colSpan={colSpan}>
      {children}
    </td>
  );
}

/** Full-width row used to host an empty state or loading skeleton. */
export function TableMessageRow({ colSpan, children }: { colSpan: number; children: ReactNode }) {
  return (
    <tr>
      <td colSpan={colSpan}>{children}</td>
    </tr>
  );
}
