"""Pydantic models for oneM2M resource types (TS-0001)."""

from __future__ import annotations
from typing import Any, Optional
from pydantic import BaseModel


class ResourceBase(BaseModel):
    ri: Optional[str] = None
    rn: Optional[str] = None
    ty: Optional[int] = None
    pi: Optional[str] = None
    ct: Optional[str] = None
    lt: Optional[str] = None
    et: Optional[str] = None
    lbl: Optional[list[str]] = None
    acpi: Optional[list[str]] = None


class CSEBase(ResourceBase):
    csi: str = ""
    cst: int = 1
    srt: list[int] = [1, 2, 3, 4, 5, 9, 23]
    poa: list[str] = []


class AE(ResourceBase):
    api: str = ""
    aei: Optional[str] = None
    poa: Optional[list[str]] = None
    rr: bool = True


class Container(ResourceBase):
    mni: int = 200
    mbs: int = 10240
    cni: int = 0
    cbs: int = 0
    ol: Optional[str] = None
    la: Optional[str] = None


class ContentInstance(ResourceBase):
    con: Any = None
    cs: Optional[int] = None
    cnf: Optional[str] = None


class Subscription(ResourceBase):
    nu: list[str] = []
    nct: int = 1
    enc: Optional[dict] = None


class Group(ResourceBase):
    mid: list[str] = []
    mnm: int = 10
    mt: Optional[int] = None
    cnm: Optional[int] = None


MODEL_FOR_TYPE: dict[int, type[ResourceBase]] = {
    5: CSEBase,
    2: AE,
    3: Container,
    4: ContentInstance,
    23: Subscription,
    9: Group,
}
