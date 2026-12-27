export default function EmptyState({ icon: Icon, children }) {
  return (
    <div className="empty">
      {Icon ? (
        <span className="empty-icon" aria-hidden="true">
          <Icon size={18} strokeWidth={1.8} />
        </span>
      ) : null}
      <p>{children}</p>
    </div>
  );
}
