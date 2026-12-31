package client

import (
	"encoding/binary"

	"github.com/PeterZerlauth/TwinCAT/ads"
)

// ECatSlaveState is one EtherCAT slave: the configured
// station address and the state machine flags.
type ECatSlaveState struct {
	StationAddress uint16
	State          uint16
}

// ECatMasterInfo is one EtherCAT master as the IO device
// state group reports it.
type ECatMasterInfo struct {
	DeviceID uint16
	DevType  uint16
	Name     string
	NetId    ads.NetId
}

// ListECatMasters lists the EtherCAT masters the device
// sees, with type, name and absolute NetId. The C++
// reference additionally counts the slaves of every
// master over a second connection; the single-target Go
// client omits that step.
func (c *Client) ListECatMasters() ([]ECatMasterInfo, error) {
	cntBlob, err := c.Read(ads.IGrpIoDeviceState, ads.IoDevOffReadCount, 4)
	if err != nil {
		return nil, err
	}
	if len(cntBlob) != 4 {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ListECatMasters")
	}
	count := binary.LittleEndian.Uint32(cntBlob)
	if count == 0 {
		return nil, nil
	}
	if count > 0xFFFF {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ListECatMasters")
	}
	idBlob, err := c.Read(ads.IGrpIoDeviceState, ads.IoDevOffReadIds, (count+1)*2)
	if err != nil {
		return nil, err
	}
	if len(idBlob) < int((count+1)*2) {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ListECatMasters")
	}
	masters := make([]ECatMasterInfo, 0, count)
	for i := uint32(1); i <= count; i++ {
		id := binary.LittleEndian.Uint16(idBlob[i*2 : i*2+2])
		info, err := c.readECatMaster(id)
		if err != nil {
			return nil, err
		}
		info.DeviceID = uint16(id)
		masters = append(masters, info)
	}
	return masters, nil
}

// readECatMaster reads one master's type, name and
// (absolute) NetId from the per-device group 0x5000+id.
func (c *Client) readECatMaster(id uint16) (ECatMasterInfo, error) {
	group := ads.IGrpIoDeviceState + uint32(id)
	var info ECatMasterInfo
	typeBlob, err := c.Read(group, ads.IoDevOffReadDevType, 2)
	if err != nil {
		return info, err
	}
	if len(typeBlob) != 2 {
		return info, ads.Check(ads.ErrInvalidData.Code, "client.ListECatMasters")
	}
	info.DevType = binary.LittleEndian.Uint16(typeBlob)

	nameBlob, err := c.Read(group, ads.IoDevOffReadIds, 254)
	if err != nil {
		return info, err
	}
	info.Name = nulString(nameBlob)

	netBlob, err := c.Read(group, ads.IoDevOffReadNetId, 6)
	if err != nil {
		return info, err
	}
	if len(netBlob) != 6 {
		return info, ads.Check(ads.ErrInvalidData.Code, "client.ListECatMasters")
	}
	copy(info.NetId[:], netBlob)
	info.NetId = info.NetId.MakeAbsolute(c.targetAddr.NetId)
	return info, nil
}

// ReadECatSlaves reads the slaves configured for the
// connected EtherCAT master: station addresses and state
// machine flags, in master order.
func (c *Client) ReadECatSlaves() ([]ECatSlaveState, error) {
	cntBlob, err := c.Read(ads.IGrpEcatCountSlave, 0, 4)
	if err != nil {
		return nil, err
	}
	if len(cntBlob) != 4 {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ReadECatSlaves")
	}
	count := binary.LittleEndian.Uint32(cntBlob)
	if count == 0 {
		return nil, nil
	}
	if count > 0xFFFF {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ReadECatSlaves")
	}
	addrBlob, err := c.Read(ads.IGrpEcatSlaveAddresses, 0, count*2)
	if err != nil {
		return nil, err
	}
	stateBlob, err := c.Read(ads.IGrpEcatSlaveStateMachine, 0, count*2)
	if err != nil {
		return nil, err
	}
	if len(addrBlob) != int(count*2) || len(stateBlob) != int(count*2) {
		return nil, ads.Check(ads.ErrInvalidData.Code, "client.ReadECatSlaves")
	}
	slaves := make([]ECatSlaveState, count)
	for i := range slaves {
		slaves[i].StationAddress = binary.LittleEndian.Uint16(addrBlob[i*2 : i*2+2])
		slaves[i].State = binary.LittleEndian.Uint16(stateBlob[i*2 : i*2+2])
	}
	return slaves, nil
}
