export default function CardHead({ icon: Icon, tone = 'blue', title, kicker }) {
  return (
    <div className="card-head">
      {Icon ? (
        <span className={`icon-tile tone-${tone}`} aria-hidden="true">
          <Icon size={17} strokeWidth={1.9} />
        </span>
      ) : null}
      <div className="card-title">
        <h2>{title}</h2>
        {kicker ? <span className="kicker">{kicker}</span> : null}
      </div>
    </div>
  );
}
