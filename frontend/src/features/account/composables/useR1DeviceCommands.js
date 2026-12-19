import { userApi } from '../../../api/endpoints/account.js'
import { registrySummary, unbindRequest } from '../model/device-registry.js'

export function useR1DeviceCommands(api = userApi) {
  return {
    list: async (owner) =>
      registrySummary((await api.getDevices()).data, owner),
    unbind: (device, command) =>
      api.unbindRegisteredDevice(device.id, unbindRequest(device, command)),
    decrease: async () => (await api.getDeviceDecrease()).data,
    saveDecrease: (selection) => api.cancelDeviceSlot(selection),
  }
}
