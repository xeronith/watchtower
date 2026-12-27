import { ChevronDown } from 'lucide-react';
import CardHead from './CardHead.jsx';

export default function CollapsiblePanel({
  id,
  title,
  kicker,
  icon,
  tone = 'blue',
  className = '',
  collapsed,
  onToggle,
  children,
  footer,
}) {
  const bodyId = `panel-${id}-body`;
  const action = collapsed ? `Expand ${title}` : `Collapse ${title}`;

  return (
    <section className={`card panel ${collapsed ? 'is-collapsed' : ''} ${className}`.trim()} data-panel={id}>
      <div className="panel-head">
        <CardHead icon={icon} tone={tone} title={title} kicker={kicker} />
        <button
          type="button"
          className="panel-toggle"
          onClick={() => onToggle(id)}
          aria-expanded={!collapsed}
          aria-controls={collapsed ? undefined : bodyId}
          aria-label={action}
          title={action}
        >
          <ChevronDown size={17} strokeWidth={2} aria-hidden="true" />
        </button>
      </div>
      {collapsed ? null : (
        <div className="panel-body" id={bodyId}>
          {children}
          {footer ? <p className="card-foot">{footer}</p> : null}
        </div>
      )}
    </section>
  );
}
