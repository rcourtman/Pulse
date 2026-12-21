import Cpu from 'lucide-solid/icons/cpu';
import Database from 'lucide-solid/icons/database';
import Monitor from 'lucide-solid/icons/monitor';
import Network from 'lucide-solid/icons/network';

import { ThresholdsTableResourceSection } from './ThresholdsTableResourceSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

const VMWARE_HOST_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk R MB/s',
  'Disk W MB/s',
  'Net In MB/s',
  'Net Out MB/s',
];
const VMWARE_VM_COLUMNS = [
  'CPU %',
  'Memory %',
  'Disk %',
  'Disk R MB/s',
  'Disk W MB/s',
  'Net In MB/s',
  'Net Out MB/s',
];
const VMWARE_DATASTORE_COLUMNS = ['Usage %'];
const VMWARE_EMPTY_MESSAGE = 'No vSphere alert targets match the current filters.';

export function ThresholdsTableVMwareTab(props: ThresholdsTableSectionProps) {
  const vmwareDefaults = () => props.tableProps.vmwareDefaults ?? {};
  const datastoreDefaults = () => ({ usage: vmwareDefaults().usage ?? 85 });
  const toggleDisableAllVMware = () =>
    props.tableProps.setDisableAllVMware(!props.tableProps.disableAllVMware());

  const setDatastoreDefaults = (
    value:
      | Record<string, number | undefined>
      | ((prev: Record<string, number | undefined>) => Record<string, number | undefined>),
  ) => {
    if (!props.tableProps.setVMwareDefaults) return;
    props.tableProps.setVMwareDefaults((prev) => {
      const next = typeof value === 'function' ? value({ usage: prev.usage }) : value;
      return { ...prev, usage: next.usage ?? 85 };
    });
  };

  return (
    <>
      <ThresholdsTableResourceSection
        {...props}
        id="vmwareHosts"
        title="Hosts"
        resources={props.state.vmwareHostsWithOverrides}
        columns={VMWARE_HOST_COLUMNS}
        icon={<Cpu class="w-5 h-5" />}
        typeKey="vmware-host"
        emptyMessage={VMWARE_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllVMware}
        onToggleGlobalDisable={toggleDisableAllVMware}
        defaults={vmwareDefaults()}
        factoryDefaults={props.tableProps.factoryVMwareDefaults}
        setGlobalDefaults={props.tableProps.setVMwareDefaults}
        onResetDefaults={props.tableProps.resetVMwareDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="vmwareVMs"
        title="Virtual Machines"
        resources={props.state.vmwareVMsWithOverrides}
        columns={VMWARE_VM_COLUMNS}
        icon={<Monitor class="w-5 h-5" />}
        typeKey="vmware-vm"
        emptyMessage={VMWARE_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllVMware}
        onToggleGlobalDisable={toggleDisableAllVMware}
        defaults={vmwareDefaults()}
        factoryDefaults={props.tableProps.factoryVMwareDefaults}
        setGlobalDefaults={props.tableProps.setVMwareDefaults}
        onResetDefaults={props.tableProps.resetVMwareDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="vmwareDatastores"
        title="Datastores"
        resources={props.state.vmwareDatastoresWithOverrides}
        columns={VMWARE_DATASTORE_COLUMNS}
        icon={<Database class="w-5 h-5" />}
        typeKey="vmware-datastore"
        emptyMessage={VMWARE_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllVMware}
        onToggleGlobalDisable={toggleDisableAllVMware}
        defaults={datastoreDefaults()}
        factoryDefaults={
          props.tableProps.factoryVMwareDefaults?.usage !== undefined
            ? { usage: props.tableProps.factoryVMwareDefaults.usage }
            : undefined
        }
        setGlobalDefaults={setDatastoreDefaults}
        onResetDefaults={props.tableProps.resetVMwareDefaults}
      />
      <ThresholdsTableResourceSection
        {...props}
        id="vmwareNetworks"
        title="Networks"
        resources={props.state.vmwareNetworksWithOverrides}
        columns={[]}
        icon={<Network class="w-5 h-5" />}
        typeKey="vmware-network"
        emptyMessage={VMWARE_EMPTY_MESSAGE}
        globalDisableFlag={props.tableProps.disableAllVMware}
        onToggleGlobalDisable={toggleDisableAllVMware}
      />
    </>
  );
}
