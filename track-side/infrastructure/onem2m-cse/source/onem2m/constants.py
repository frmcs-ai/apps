"""oneM2M resource types, response codes, and short-name mappings (TS-0001)."""


class ResourceType:
    ACP = 1
    AE = 2
    CNT = 3       # Container
    CIN = 4       # ContentInstance
    CSE_BASE = 5
    GRP = 9       # Group
    REMOTE_CSE = 16  # remoteCSE — peer CSE registered for Mcc (TS-0001 §9.6.4)
    SUB = 23      # Subscription


RESOURCE_TYPE_NAMES = {
    ResourceType.ACP: "accessControlPolicy",
    ResourceType.AE: "ae",
    ResourceType.CNT: "cnt",
    ResourceType.CIN: "cin",
    ResourceType.CSE_BASE: "cb",
    ResourceType.GRP: "grp",
    ResourceType.REMOTE_CSE: "csr",
    ResourceType.SUB: "sub",
}

# Wrapper key used in oneM2M JSON representation: {"m2m:<name>": {...}}
RESOURCE_WRAPPER = {
    ResourceType.ACP: "m2m:acp",
    ResourceType.AE: "m2m:ae",
    ResourceType.CNT: "m2m:cnt",
    ResourceType.CIN: "m2m:cin",
    ResourceType.CSE_BASE: "m2m:cb",
    ResourceType.GRP: "m2m:grp",
    ResourceType.REMOTE_CSE: "m2m:csr",
    ResourceType.SUB: "m2m:sub",
}


class ResponseCode:
    OK = 2000
    CREATED = 2001
    DELETED = 2002
    UPDATED = 2004
    BAD_REQUEST = 4000
    ACCESS_DENIED = 4101
    FORBIDDEN = 4103
    NOT_FOUND = 4004
    OPERATION_NOT_ALLOWED = 4005
    CONFLICT = 4105
    INTERNAL_ERROR = 5000


class Operation:
    CREATE = 1
    RETRIEVE = 2
    UPDATE = 3
    DELETE = 4


# Allowed child resource types per parent type
ALLOWED_CHILDREN = {
    ResourceType.CSE_BASE:   [ResourceType.AE, ResourceType.CNT, ResourceType.ACP,
                              ResourceType.GRP, ResourceType.REMOTE_CSE, ResourceType.SUB],
    ResourceType.AE:         [ResourceType.CNT, ResourceType.GRP, ResourceType.SUB],
    ResourceType.CNT:        [ResourceType.CIN, ResourceType.CNT, ResourceType.SUB],
    ResourceType.CIN:        [],
    ResourceType.GRP:        [ResourceType.SUB],
    ResourceType.ACP:        [ResourceType.SUB],
    ResourceType.REMOTE_CSE: [ResourceType.SUB, ResourceType.CNT],
    ResourceType.SUB:        [],
}

# Attributes required when creating each resource type
REQUIRED_CREATE_ATTRS = {
    ResourceType.AE:         ["api"],
    ResourceType.CNT:        [],
    ResourceType.CIN:        ["con"],
    ResourceType.SUB:        ["nu"],
    ResourceType.GRP:        ["mid"],
    ResourceType.ACP:        ["pv", "pvs"],
    # remoteCSE (TS-0001 §9.6.4): cb = CSEBase-of-the-remote-CSE,
    # csi = remote CSE-ID, rr = request-reachability flag.
    ResourceType.REMOTE_CSE: ["cb", "csi", "rr"],
}

# Resource types where rn is mandatory on create
RN_REQUIRED = {ResourceType.AE, ResourceType.CNT, ResourceType.SUB,
               ResourceType.GRP, ResourceType.ACP, ResourceType.REMOTE_CSE}

# Immutable resource types (cannot be updated)
IMMUTABLE_TYPES = {ResourceType.CIN}
