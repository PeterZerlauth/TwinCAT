// adstool: Go port of the C++ AdsTool CLI.
package main

// usage.go — port of usage() and version() from AdsTool main.cpp.

import (
	"fmt"
	"os"
)

// usageText is the verbatim usage body of the C++ usage() raw string.
const usageText = `
USAGE:
	[<target[:port]>] [OPTIONS...] <command> [CMD_OPTIONS...] [<command_parameter>...]

	target: AmsNetId, hostname or IP address of your target
	port: AmsPort if omitted the default is command specific

OPTIONS:
	--connect-timeout=<ms> Give up connecting to --gw or --tls-gw after <ms> milliseconds (standalone mode only, default: 20000)
	--gw=<hostname> or IP address of your AmsNetId target (mandatory in standalone mode)
	--help Show this message on stdout
	--localams=<netid> Specify your own AmsNetId (by default derived from local IP + ".1.1")
	--log-level=<verbosity> Messages will be shown if their own level is equal or less to verbosity.
		0 verbose | Show all messages, even if they are only useful to developers
		1 info    | (DEFAULT) Show everything, but the verbose stuff
		2 warn    | Don't show informational messages, just warnings and errors
		3 error   | Don't care about warnigs, show errors only
		4 silent  | Stay silent, don't log anything
	--retry=<retries> Number of attemps to retry the entire command.
	--tls-ca=<file> Use certificates signed by a shared CA, instead of self-signed ones. <file> contains that CA (PEM).
	--tls-cert=<file> Your certificate and its private key (PEM), or an OpenSSL store URI, like "pkcs11:..." for a
		YubiKey. Keys in a TPM or on a token work, if tpm2-openssl or pkcs11-provider is installed (needs --tls-gw)
	--tls-credentials=<file> Let --tls-gw add a route for --tls-cert, authorized by the credentials of a user on it.
		<file> contains lines "username=<user>" and "password=<password>", like for mount.cifs.
		Later connections with the certificate don't need them anymore.
	--tls-fingerprint=<sha256> of the certificate of --tls-gw, see command 'fingerprint'
	--tls-gw=<hostname> or IP address of your AmsNetId target, like --gw, but with Secure ADS to TCP port 8016.
		Needs --tls-cert and --tls-fingerprint or --tls-ca.
	--version Show version on stdout

COMMANDS:
	addroute [CMD_OPTIONS...]
		Add an ADS route to a remote TwinCAT system. CMD_OPTIONS are:
		--addr=<hostname> or IP address of the routes destination
		--netid=<AmsNetId> of the routes destination
		--password=<password> for the user on the remote TwinCAT system
		--username=<user> on the remote TwinCAT system (optional, defaults to Administrator)
		--routename=<name> of the new route on the remote TwinCAT system (optional, defaults to --addr)
	examples:
		Use Administrator account to add a route with the same name as destinations address
		$ adstool 192.168.0.231 addroute --addr=192.168.0.1 --netid=192.168.0.1.1.1 --password=1

		Use 'guest' account to add a route with a selfdefined name
		$ adstool 192.168.0.231 addroute --addr=192.168.0.1 --netid=192.168.0.1.1.1 --password=1 --username=guest --routename=Testroute

	dc-diag <activate|deactivate|clear|print>
		Manage the state of the Distributed Clock Diagnosis for a given EtherCAT Master.
		To get the NetId of the EtherCAT Master use the 'ecat list-masters' command.
	examples:
		Activate the DC Diagnosis. To get accurate results, the TwinCAT System should be in run mode
		$ adstool 5.121.233.243.2.1 dc-diag activate

		Deactivate the DC Diagnosis
		$ adstool 5.121.233.243.2.1 dc-diag deactivate

		Reset the packet counts of the DC Diagnosis
		$ adstool 5.121.233.243.2.1 dc-diag clear

		Print out the packet counts of the DC Diagnosis
		$ adstool 5.121.233.243.2.1 dc-diag print

	ecat list-masters
		Print a list of all active EtherCAT Masters and their respective AmsNetIds to stdout

	ecat list-slaves
		Print the address and state of each slave configured for the EtherCAT Master <target> to stdout.
		To get the NetId of the EtherCAT Master use the 'ecat list-masters' command.
	examples:
		Show the state of all slaves, the third one is missing on the bus
		$ adstool 5.121.233.243.2.1 ecat list-slaves
		1001 | OP
		1002 | OP
		1003 | INIT NO_COMM

	file read <path>
		Dump content of the file from <path> to stdout
	examples:
		Make a local backup of explorer.exe:
		$ adstool 5.24.37.144.1.1 file read 'C:\Windows\explorer.exe' > ./explorer.exe

		Show content of a text file:
		$ adstool 5.24.37.144.1.1 file read 'C:\Temp\hello world.txt'
		Hello World!

	file delete <path>
		Delete a file from <path>.
	examples:
		Delete a file over ADS and check if it still exists
		$ adstool 5.24.37.144.1.1 file delete 'C:\Temp\hello world.txt'
		$ adstool 5.24.37.144.1.1 file read 'C:\Temp\hello world.txt'
		$ echo \$?
		1804

	file rename [--overwrite] <source> <destination>
		Rename or move a file from <source> to <destination>. Pass --overwrite to
		replace an already existing destination file.
	examples:
		Rename a file over ADS:
		$ adstool 5.24.37.144.1.1 file rename 'C:\Temp\old.txt' 'C:\Temp\new.txt'

		Overwrite an existing destination file:
		$ adstool 5.24.37.144.1.1 file rename --overwrite 'C:\Temp\a.txt' 'C:\Temp\b.txt'

	file write [--append] <path>
		Read data from stdin write to the file at <path>.
	examples:
		Write text directly into a file:
		$ printf 'Hello World!' | adstool 5.24.37.144.1.1 file write 'C:\Temp\hello world.txt'

		Copy local file to remote:
		$ adstool 5.24.37.144.1.1 file write 'C:\Windows\explorer.exe' < ./explorer.exe

	file find [--maxdepth=<depth>] <path>
		Find files the given path.
	examples:
		Show all files and directories in "C:/TwinCAT"
		$ adstool 5.24.37.144.1.1 file find 'C:/TwinCAT'

		Show only direct children of "C:/TwinCAT"
		$ adstool 5.24.37.144.1.1 file find --maxdepth=1 'C:/TwinCAT'

		Test if file or directory exists
		$ adstool 5.24.37.144.1.1 file find --maxdepth=0 'C:/TwinCAT'

	fingerprint
		Read the fingerprint of the certificate a remote TwinCAT router uses for
		Secure ADS. --tls-fingerprint needs it to identify the router.
		$ adstool 192.168.0.231 fingerprint

	license < onlineinfo | platformid | systemid | volumeno >
		Read license information from device.
	examples:
		Show active licenses on device
		$ adstool 5.24.37.144.1.1 license onlineinfo
		OrderNo.;Instances;Status;License
		TC1000;CPU;Valid;TC3 ADS
		TC1100;CPU;Valid;TC3 IO
		TC1200;CPU;Valid;TC3 PLC

		Read platformid from device
		$ adstool 5.24.37.144.1.1 license platformid
		50

		Read systemid from device
		$ adstool 5.24.37.144.1.1 license systemid
		95EEFDE0-0392-1452-275F-1BF9ACCB924E
		50

		Read volume licence number from device
		$ adstool 5.24.37.144.1.1 license volumeno
		123456

	netid
		Read the AmsNetId from a remote TwinCAT router
		$ adstool 192.168.0.231 netid

	pciscan <pci_id>
		Show PCI devices with <pci_id>
	examples:
		List PCI CCAT devices:
		$ adstool 5.24.37.144.1.1 pciscan 0x15EC5000
		PCI devices found: 2
		3:0 @ 0x4028629004
		7:0 @ 0x4026531852

	plc read-symbol <name>
		Read the value of the symbol described by <name> and print it to stdout.
	examples:
		$ adstool 5.24.37.144.1.1 plc read-symbol "MAIN.nNum1"

	plc write-symbol <name> <value>
		Write the <value> to the symbol described by <name>
	examples:
		$ adstool 5.24.37.144.1.1 plc write-symbol "MAIN.nNum1" 10
		$ adstool 5.24.37.144.1.1 plc write-symbol "MAIN.nNum1" 0xA

	plc show-symbols
		Print information about all PLC symbols to stdout in JSON format.
	examples:
		Write PLC symbol information into an out.json file
		$ adstool 5.24.37.144.1.1 plc show-symbols > out.json

	raw [--read=<number_of_bytes>] <IndexGroup> <IndexOffset>
		This command gives low level access to:
		- AdsSyncReadReqEx2()
		- AdsSyncReadWriteReqEx2()
		- AdsSyncWriteReqEx()
		Read/write binary data at every offset with every length. Data
		to write is provided through stdin. Length of the data to write
		is determined through the number of bytes provided. If --read
		is not provided, the underlying method used will be pure write
		request (AdsSyncWriteReqEx()). If no data is provided on stdin,
		--read is mandatory and a pure read request (AdsSyncReadReqEx2())
		is send. If both, data through stdin and --read, are available,
		a readwrite request will be send (AdsSyncReadWriteReqEx2()).

                Read 10 bytes from TC3 PLC index group 0x4040 offset 0x1 into a file:
		$ adstool 5.24.37.144.1.1:851 raw --read=10 "0x4040" "0x1" > read.bin

		Write data from file to TC3 PLC index group 0x4040 offset 0x1:
		$ adstool 5.24.37.144.1.1 raw "0x4040" "0x1" < read.bin

		Write data from write.bin to TC3 PLC index group 0xF003 offset 0x0
		and read result into read.bin:
		$ adstool 5.24.37.144.1.1 raw --read=4 "0xF003" "0x0" < write.bin > read.bin

	registry export <key>
		Export registry key to stdout
	examples:
		Write registry key to stdout
		$ adstool 5.24.37.144.1.1 registry export 'HKEY_LOCAL_MACHINE\Software\Beckhoff\TwinCAT3'

	registry import
		Import registry from stdin
	examples:
		Import registry settings from a file, which was exported with RegEdit.exe on Windows
		$ dos2unix < file.reg | adstool 5.24.37.144.1.1 registry import

	rtime read-latency
		Read rtime latency information.
	examples:
		Read maximum rtime latency
		$ adstool 5.24.37.144.1.1 rtime read-latency
		6

	rtime reset-latency
		Show current maximum rtime latency and reset.
	examples:
		Read old maximum rtime latency and reset:
		$ adstool 5.24.37.144.1.1 rtime reset-latency
		6
		Show new maximum rtime latency:
		$ adstool 5.24.37.144.1.1 rtime read-latency
		1

	rtime set-shared-cores <num_shared_cores>
		Configure the number of shared cores. All remaining cores will be isolated.
		To configure all cores as shared use 0xffffffff for num_shared_cores.
		If the requested core configuration is already active on the device the tool
		will return ADSERR_DEVICE_EXISTS -> 1807 mod 256 -> 15. And the text:
		"Requested shared core configuration already active, no change applied."
	examples:
		Isolate all but one core
		$ adstool 5.24.37.144.1.1 rtime set-shared-cores 1

		Set all cores as shared core
		$ adstool 5.24.37.144.1.1 rtime set-shared-cores 0xffffffff

	startprocess [--directory=<directory>] [--hidden] <application> [<commandline>]
		Starts a new process <application> on the target device, optionally using the specified <commandline>
		and a different starting <directory>. For Windows targets the --hidden flag can be used to hide the
		application window.
	examples:
		List all files with details from the /var/log folder and write the result to /tmp/output.txt
		$ adstool 5.24.37.144.1.1 startprocess --directory=/var/log /usr/bin/ls "-l --all > /tmp/output.txt"

	state [--compare] [<value>...]
		Read or write the ADS state of the device at AmsPort (default 10000).
		ADS states are documented here:
		https://infosys.beckhoff.com/english.php?content=../content/1033/tc3_adsdll2/117556747.html
		Without a <value> the current state is printed. With one <value> that
		state is requested. With --compare nothing is written, we exit 0 when
		the current state is one of the given <value>s and non zero otherwise,
		which is what makes --retry wait for a state.
	examples:
		Check if TwinCAT is in RUN:
		$ adstool 5.24.37.144.1.1 state
		5

		Switch TwinCAT to CONFIG mode by requesting RECONFIG (16).
		$ adstool 5.24.37.144.1.1 state 16
		$ adstool 5.24.37.144.1.1 --retry=60 state --compare 15

		Wait about one minute for TwinCAT to report either RUN or CONFIG mode:
		$ adstool 5.24.37.144.1.1 --retry=60 state --compare 5 15

	sysserv reconfig [--timeout=<seconds>]
		Trigger TwinCAT reconfig and wait until it finished.
		Waits up to --timeout seconds (default 30).
	examples:
		Trigger a reconfiguration and wait up to 30 seconds for completion:
		$ adstool 5.24.37.144.1.1 sysserv reconfig

		Wait up to two minutes for the reconfiguration to complete:
		$ adstool 5.24.37.144.1.1 sysserv reconfig --timeout=120

	var [--type=<DATATYPE>] <variable name> [<value>]
		Reads/Write from/to a given PLC variable.
		If value is not set, a read operation will be executed. Otherwise 'value' will
		be written to the variable.

		On read, the content of a given PLC variable is written to stdout. Format of the
		output depends on DATATYPE.

		On write, <value> is written to the given PLC variable in an appropriate manner for
		that datatype. For strings, <value> will be written as-is. For integers
		value will be interpreted as decimal unless it starts with "0x". In that
		case it will be interpreted as hex.
	DATATYPE:
		BOOL -> default output as decimal
		BYTE -> default output as decimal
		WORD -> default output as decimal
		DWORD -> default output as decimal
		LWORD -> default output as decimal
		STRING -> default output as raw bytes
		...
	examples:
		Read number as decimal:
		$ adstool 5.24.37.144.1.1 var --type=DWORD "MAIN.nNum1"
		10

		Read string:
		$ adstool 5.24.37.144.1.1 var --type=STRING "MAIN.sString1"
		Hello World!

		Write a number:
		$ adstool 5.24.37.144.1.1 var --type=DWORD "MAIN.nNum1" "100"

		Write a hexvalue:
		$ adstool 5.24.37.144.1.1 var --type=DWORD "MAIN.nNum1" "0x64"

		Write string:
		$ adstool 5.24.37.144.1.1 var --type=STRING "MAIN.sString1" "Hello World!"
		$ adstool 5.24.37.144.1.1 var --type=STRING "MAIN.sString1"
		Hello World!

		Use quotes to write special characters:
		$ adstool 5.24.37.144.1.1 var "MAIN.sString1" "STRING" "\"Hello World\""
		$ adstool 5.24.37.144.1.1 var "MAIN.sString1" "STRING"
		"Hello World!"

`

// version ports version(): prints the AdsLib version string, returns 0.
func version() int {
	fmt.Print("113.0.39-1\n")
	return 0
}

// usage ports usage(): an empty message prints usageText to stdout and
// exits 0; otherwise message + usageText go to stderr and it exits 1.
func usage(errorMessage string) {
	if errorMessage == "" {
		fmt.Print(usageText)
		os.Exit(0)
	}
	fmt.Fprint(os.Stderr, errorMessage+usageText)
	os.Exit(1)
}
