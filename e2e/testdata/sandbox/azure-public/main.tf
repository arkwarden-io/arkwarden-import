# Resources the public access sandbox test (TestSandboxAzurePublicAccess, in
# sandbox_azure_public_access_test.go) creates in a real Azure subscription to
# prove what --check-public-access answers: a virtual machine for each answer,
# in a network of its own, which the test also connects to from outside. The
# listeners accept a connection and close it, serving nothing; no security
# group lets SSH in, no machine has an identity, and none needs a way out.
# Seven Standard_B1s machines and six Standard public IPs cost by the hour, so
# it is destroyed as soon as the run has checked it. All of it is in the
# estate's resource group, which the sandbox bootstrap
# (testdata/sandbox/azure-bootstrap) creates.
# The provider signs in through the ARM_* variables the test sets.

terraform {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "= 5.16.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "= 3.9.1"
    }
    tls = {
      source  = "hashicorp/tls"
      version = "= 4.4.2"
    }
  }
}

variable "suffix" {
  description = "Tells apart the estates of runs in the same resource group, such as one per engine."
  type        = string
  default     = "terraform"
}

variable "resource_group" {
  description = "The estate's resource group, which the bootstrap creates."
  type        = string
  default     = "arkwarden-import-sandbox"
}

provider "azurerm" {
  features {
    virtual_machine {
      delete_os_disk_on_deletion     = true
      skip_shutdown_and_force_delete = true
    }
  }
}

data "azurerm_resource_group" "sandbox" {
  name = var.resource_group
}

resource "random_string" "id" {
  length  = 6
  upper   = false
  special = false
}

locals {
  name     = "ih-sbx-${var.suffix}-${random_string.id.result}"
  location = data.azurerm_resource_group.sandbox.location
  rg       = data.azurerm_resource_group.sandbox.name
  tags     = { project = "arkwarden-import-sandbox", arkwarden-import-sandbox = var.suffix }

  # The ports the test expects and probes: sandboxPublicPorts.
  ports = ["8080", "8443"]

  subnets = {
    # No security group and no route table.
    open = "10.66.1.0/24"
    # A security group that allows too.
    both = "10.66.2.0/24"
    # A security group that denies the internet.
    denied = "10.66.3.0/24"
    # Sends the internet's traffic to an appliance that isn't there.
    appliance = "10.66.4.0/24"
  }

  # group is the source and destination of the security group on the
  # machine's network interface, null for none. Every machine listens on
  # every port of ports.
  internet = { source = "Internet", destination = "*", ports = local.ports }
  machines = {
    nic_allowed = { subnet = "open", address = "10.66.1.10", public = true, group = local.internet }
    # Both groups name the private address, and one port alone.
    both_allowed  = { subnet = "both", address = "10.66.2.10", public = true, group = { source = "Internet", destination = "10.66.2.10/32", ports = ["8080"] } }
    private       = { subnet = "open", address = "10.66.1.11", public = false, group = local.internet }
    no_group      = { subnet = "open", address = "10.66.1.12", public = true, group = null }
    subnet_denied = { subnet = "denied", address = "10.66.3.10", public = true, group = local.internet }
    appliance     = { subnet = "appliance", address = "10.66.4.10", public = true, group = local.internet }
    service_tag   = { subnet = "open", address = "10.66.1.13", public = true, group = { source = "AzureCloud", destination = "*", ports = local.ports } }
  }

  subnet_groups = {
    both   = { access = "Allow", destination = "10.66.2.10/32", ports = ["8080"] }
    denied = { access = "Deny", destination = "*", ports = local.ports }
  }

  public  = { for k, m in local.machines : k => m if m.public }
  grouped = { for k, m in local.machines : k => m if m.group != null }

  # A listener on each port, with the Python of the image: nothing is
  # downloaded.
  custom_data = <<-EOT
    #!/bin/sh
    cat > /usr/local/bin/ih-listen.py <<'PY'
    import socket, sys
    server = socket.create_server(("", int(sys.argv[1])))
    while True:
        server.accept()[0].close()
    PY
    for port in ${join(" ", local.ports)}; do
      systemd-run --unit="ih-listen-$port" /usr/bin/python3 /usr/local/bin/ih-listen.py "$port"
    done
  EOT
}

resource "azurerm_virtual_network" "main" {
  name                = local.name
  location            = local.location
  resource_group_name = local.rg
  address_space       = ["10.66.0.0/16"]
  tags                = local.tags
}

resource "azurerm_subnet" "main" {
  for_each             = local.subnets
  name                 = each.key
  resource_group_name  = local.rg
  virtual_network_name = azurerm_virtual_network.main.name
  address_prefixes     = [each.value]
}

resource "azurerm_network_security_group" "subnet" {
  for_each            = local.subnet_groups
  name                = "${local.name}-subnet-${each.key}"
  location            = local.location
  resource_group_name = local.rg
  tags                = local.tags
}

resource "azurerm_network_security_rule" "subnet" {
  for_each                    = local.subnet_groups
  name                        = "ports"
  resource_group_name         = local.rg
  network_security_group_name = azurerm_network_security_group.subnet[each.key].name
  priority                    = 100
  direction                   = "Inbound"
  access                      = each.value.access
  protocol                    = "Tcp"
  source_port_range           = "*"
  destination_port_ranges     = each.value.ports
  source_address_prefix       = "Internet"
  destination_address_prefix  = each.value.destination
}

resource "azurerm_subnet_network_security_group_association" "main" {
  for_each                  = local.subnet_groups
  subnet_id                 = azurerm_subnet.main[each.key].id
  network_security_group_id = azurerm_network_security_group.subnet[each.key].id
}

resource "azurerm_route_table" "appliance" {
  name                = local.name
  location            = local.location
  resource_group_name = local.rg
  tags                = local.tags
}

# Nothing has the next hop's address.
resource "azurerm_route" "appliance" {
  name                   = "appliance"
  resource_group_name    = local.rg
  route_table_name       = azurerm_route_table.appliance.name
  address_prefix         = "0.0.0.0/0"
  next_hop_type          = "VirtualAppliance"
  next_hop_in_ip_address = "10.66.250.4"
}

resource "azurerm_subnet_route_table_association" "appliance" {
  subnet_id      = azurerm_subnet.main["appliance"].id
  route_table_id = azurerm_route_table.appliance.id
}

resource "azurerm_public_ip" "main" {
  for_each            = local.public
  name                = "${local.name}-${replace(each.key, "_", "-")}"
  location            = local.location
  resource_group_name = local.rg
  sku                 = "Standard"
  allocation_method   = "Static"
  tags                = local.tags
}

resource "azurerm_network_interface" "main" {
  for_each            = local.machines
  name                = "${local.name}-${replace(each.key, "_", "-")}"
  location            = local.location
  resource_group_name = local.rg
  tags                = local.tags

  ip_configuration {
    name                          = "internal"
    subnet_id                     = azurerm_subnet.main[each.value.subnet].id
    private_ip_address_allocation = "Static"
    private_ip_address            = each.value.address
    public_ip_address_id          = each.value.public ? azurerm_public_ip.main[each.key].id : null
  }
}

# "nic-" keeps the name of machine subnet_denied's group apart from subnet denied's.
resource "azurerm_network_security_group" "nic" {
  for_each            = local.grouped
  name                = "${local.name}-nic-${replace(each.key, "_", "-")}"
  location            = local.location
  resource_group_name = local.rg
  tags                = local.tags
}

resource "azurerm_network_security_rule" "nic" {
  for_each                    = local.grouped
  name                        = "ports"
  resource_group_name         = local.rg
  network_security_group_name = azurerm_network_security_group.nic[each.key].name
  priority                    = 100
  direction                   = "Inbound"
  access                      = "Allow"
  protocol                    = "Tcp"
  source_port_range           = "*"
  destination_port_ranges     = each.value.group.ports
  source_address_prefix       = each.value.group.source
  destination_address_prefix  = each.value.group.destination
}

resource "azurerm_network_interface_security_group_association" "nic" {
  for_each                  = local.grouped
  network_interface_id      = azurerm_network_interface.main[each.key].id
  network_security_group_id = azurerm_network_security_group.nic[each.key].id
}

# Azure takes no Linux machine without a password or a key: this one's
# private half stays in the state, and no group lets SSH in.
resource "tls_private_key" "vm" {
  algorithm = "RSA"
  rsa_bits  = 4096
}

resource "azurerm_linux_virtual_machine" "main" {
  for_each              = local.machines
  name                  = "${local.name}-${replace(each.key, "_", "-")}"
  computer_name         = replace(each.key, "_", "-")
  location              = local.location
  resource_group_name   = local.rg
  size                  = "Standard_B1s"
  admin_username        = "ihsbx"
  network_interface_ids = [azurerm_network_interface.main[each.key].id]
  custom_data           = base64encode(local.custom_data)
  tags                  = local.tags

  admin_ssh_key {
    username   = "ihsbx"
    public_key = tls_private_key.vm.public_key_openssh
  }

  os_disk {
    name                 = "${local.name}-${replace(each.key, "_", "-")}-os"
    caching              = "ReadWrite"
    storage_account_type = "Standard_LRS"
  }

  source_image_reference {
    publisher = "Canonical"
    offer     = "ubuntu-24_04-lts"
    sku       = "server"
    version   = "latest"
  }

  # The filters are there before anything can connect.
  depends_on = [
    azurerm_subnet_network_security_group_association.main,
    azurerm_subnet_route_table_association.appliance,
    azurerm_network_interface_security_group_association.nic,
    azurerm_network_security_rule.subnet,
    azurerm_network_security_rule.nic,
    azurerm_route.appliance,
  ]
}
