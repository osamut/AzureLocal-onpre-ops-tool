@{
    # SDN Express config: VM-based Network Controller only (1 NC, no SLB/Gateway), no VLAN.
    # Run SDNExpress.ps1 on ALNODE01 so VHDPath/VMLocation are local CSV paths.
    ScriptVersion        = '4.2'

    # Folder containing the generalized (sysprep'd) Windows Server 2025 Datacenter VHDX.
    VHDPath              = 'C:\ClusterStorage\UserStorage_1\e21cd4196d38256\SDN\VHD'
    VHDFile              = 'TestVM01.vhdx'
    VMLocation           = 'C:\ClusterStorage\UserStorage_1\e21cd4196d38256\SDN\VMs'

    JoinDomain           = 'osamut.net'

    SDNMacPoolStart      = '00-1D-D8-3F-00-00'
    SDNMacPoolEnd        = '00-1D-D8-3F-FF-FF'

    ManagementSubnet     = '10.1.0.0/16'
    ManagementGateway    = '10.1.0.1'
    ManagementDNS        = @('10.1.1.5')
    ManagementVLANID     = 0
    DomainJoinUsername   = 'OSAMUT\labadmin'
    LocalAdminDomainUser = 'OSAMUT\labadmin'
    NCUsername           = 'OSAMUT\labadmin'

    # Must be registered in DNS (A record -> 10.1.44.50) or created by SDN Express.
    RestName             = 'alnc.osamut.net'

    # REST client authentication (required by SDN Express): AD security groups, create them first.
    ManagementSecurityGroup = 'OSAMUT\SDNMgmt'
    ClientSecurityGroup     = 'OSAMUT\SDNClients'

    UseCertBySubject     = 1
    MuxPAIpAllocationMethod = 0
    IsSiteAware          = $false

    NCs = @(
        @{ComputerName='ALNC01'; HostName='ALNODE01'; ManagementIP='10.1.44.50'}
    )
    Muxes    = @()
    Gateways = @()

    HyperVHosts = @('ALNODE01', 'ALNODE02')

    SwitchName       = 'ConvergedSwitch(management_compute)'

    # Smallest practical size for a lab NC; raise to 6GB if the NC services fail to start.
    VMMemory         = 4GB
    VMProcessorCount = 2

    EnableHealthFaults = 1
}


