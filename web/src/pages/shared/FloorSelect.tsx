import { useIntl } from 'react-intl';
import { ErrorAlert, Select } from '../../components';
import { useFloors } from './useFloors';

const NO_FLOOR = 'none';

/** The floor of a room, the highest first as in the house; nothing until a floor exists. */
export function FloorSelect({ value, onChange, isDisabled }: {
  readonly value: string | null;
  readonly onChange: (floorId: string | null) => void;
  readonly isDisabled: boolean;
}) {
  const intl = useIntl();
  const { floors, state, refresh } = useFloors();
  if (state.status === 'error') return <ErrorAlert error={state.error} onRetry={() => void refresh()} />;
  if (floors.length === 0) return null;
  return (
    <Select
      label={intl.formatMessage({ id: 'rooms.form.floor' })}
      options={[
        ...floors.map(({ id, name }) => ({ id, label: name })).reverse(),
        { id: NO_FLOOR, label: intl.formatMessage({ id: 'rooms.form.noFloor' }) },
      ]}
      value={value ?? NO_FLOOR}
      onChange={(id) => onChange(id === NO_FLOOR ? null : id)}
      isDisabled={isDisabled}
    />
  );
}
